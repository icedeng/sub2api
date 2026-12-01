package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

const (
	qualityBatchLimit    = 100
	qualityQuestionLimit = 20
)

type qualityDB interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type WayviaQualityService struct {
	db          *sql.DB
	tester      *AccountTestService
	concurrency *ConcurrencyService
	secret      []byte
	instance    uuid.UUID
	startOnce   sync.Once
	cancel      context.CancelFunc
	done        chan struct{}
}

func newWayviaQualityService(db *sql.DB, tester *AccountTestService, concurrency *ConcurrencyService, secret string) *WayviaQualityService {
	return &WayviaQualityService{db: db, tester: tester, concurrency: concurrency, secret: []byte(secret), instance: uuid.New(), done: make(chan struct{})}
}

func (s *AccountTestService) Quality() *WayviaQualityService { return s.quality }

type QualitySelection struct {
	AccountIDs  []int64 `json:"account_ids"`
	QuestionIDs []int64 `json:"question_ids"`
	Model       string  `json:"model"`
	Effort      string  `json:"effort"`
}

type QualitySchedule struct {
	QualitySelection
	Enabled         bool   `json:"enabled"`
	IntervalMinutes int    `json:"interval_minutes"`
	IntervalOption  string `json:"interval_option"`
}

type qualityTarget struct {
	AccountID     int64    `json:"account_id"`
	Name          string   `json:"name"`
	Reason        string   `json:"reason,omitempty"`
	UpstreamModel string   `json:"upstream_model,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
	key           string
}

func qualityAffected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return qualityMissing
	}
	return err
}

func qualityIDs(ids []int64, max int) ([]int64, error) {
	if len(ids) == 0 || len(ids) > max {
		return nil, qualityInvalid("请选择至少一项，并减少单批选择数量")
	}
	out := slices.Clone(ids)
	slices.Sort(out)
	for i, id := range out {
		if id <= 0 || i > 0 && out[i-1] == id {
			return nil, qualityInvalid("选择项无效或重复")
		}
	}
	return out, nil
}

func qualityAccountReason(a *Account, usable bool) string {
	switch {
	case a == nil:
		return "账号已删除"
	case a.Platform != PlatformOpenAI || a.IsCredentialShadow() || a.IsOpenAIAgentIdentity() ||
		(a.Type != AccountTypeOAuth && a.Type != AccountTypeAPIKey):
		return "仅支持普通 OpenAI OAuth 和 OpenAI 兼容 API Key 文本检测"
	case a.Type == AccountTypeAPIKey && a.GetOpenAIProtocolAPIKey() == "":
		return "账号缺少 API Key"
	case a.Type == AccountTypeOAuth && a.GetOpenAIAccessToken() == "":
		return "账号缺少 OAuth 访问凭据"
	case usable && !a.IsSchedulable():
		return "账号已停用、暂不可用或出站不可用"
	default:
		return ""
	}
}

func (s *WayviaQualityService) target(a *Account, id int64, model, effort string, usable bool) qualityTarget {
	t := qualityTarget{AccountID: id, Reason: qualityAccountReason(a, usable)}
	if a == nil {
		return t
	}
	t.Name = a.Name
	if t.Reason != "" || model == "" {
		return t
	}
	t.UpstreamModel = a.GetMappedModel(model)
	if a.Type == AccountTypeOAuth {
		t.UpstreamModel = normalizeOpenAIModelForUpstream(a, t.UpstreamModel)
	}
	name := strings.ToLower(t.UpstreamModel)
	if !a.IsModelSupported(model) || name == "" || isOpenAIImageModel(name) ||
		strings.Contains(name, "embedding") || strings.Contains(name, "moderation") ||
		strings.Contains(name, "realtime") || strings.Contains(name, "transcribe") ||
		strings.Contains(name, "whisper") || strings.Contains(name, "tts") || strings.HasPrefix(name, "sora") {
		t.Reason = "账号不支持所选文本模型"
		return t
	}
	if a.Type == AccountTypeAPIKey && a.GetOpenAIBaseURL() != "" {
		if _, err := s.tester.validateUpstreamBaseURL(a.GetOpenAIBaseURL()); err != nil {
			t.Reason = "账号的上游地址无效"
			return t
		}
	}
	switch {
	case strings.HasPrefix(name, "gpt-5"), strings.HasPrefix(name, "gpt-6"):
		for _, item := range configuredCodexGPTReasoningLevels(name) {
			t.Efforts = append(t.Efforts, item.Effort)
		}
	case strings.HasPrefix(name, "o1"), strings.HasPrefix(name, "o3"), strings.HasPrefix(name, "o4"):
		t.Efforts = []string{"low", "medium", "high"}
	}
	if effort != "" && !slices.Contains(t.Efforts, effort) {
		t.Reason = "模型不支持所选推理强度"
	}
	credential := a.GetOpenAIProtocolAPIKey()
	if a.Type == AccountTypeOAuth {
		credential = a.GetChatGPTAccountID()
		if credential == "" {
			credential = a.GetOpenAIRefreshToken()
		}
		if credential == "" {
			credential = a.GetOpenAIAccessToken()
		}
	}
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(a.Type + "\x00" + credential))
	t.key = hex.EncodeToString(mac.Sum(nil))
	return t
}

func (s *WayviaQualityService) loadTargets(ctx context.Context, ids []int64, model, effort string, usable bool) ([]qualityTarget, error) {
	accounts, err := s.tester.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*Account, len(accounts))
	for _, a := range accounts {
		byID[a.ID] = a
	}
	targets := make([]qualityTarget, 0, len(ids))
	for _, id := range ids {
		targets = append(targets, s.target(byID[id], id, model, effort, usable))
	}
	return targets, nil
}

func (s *WayviaQualityService) AddAccounts(ctx context.Context, ids []int64) error {
	ids, err := qualityIDs(ids, qualityBatchLimit)
	if err != nil {
		return err
	}
	targets, err := s.loadTargets(ctx, ids, "", "", false)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, target := range targets {
		if target.Reason != "" {
			return qualityInvalid(target.Name + " " + target.Reason)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO wayvia_quality_accounts (account_id,account_name) VALUES ($1,$2)
			ON CONFLICT (account_id) DO UPDATE SET removed_at=NULL,account_name=EXCLUDED.account_name
			WHERE wayvia_quality_accounts.removed_at IS NOT NULL`, target.AccountID, target.Name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func lockQualityAccounts(ctx context.Context, tx *sql.Tx, ids []int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT account_id FROM wayvia_quality_accounts
		WHERE account_id=ANY($1) AND removed_at IS NULL ORDER BY account_id FOR UPDATE`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	count := 0
	for rows.Next() {
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(ids) {
		return qualityInvalid("有账号尚未加入检测列表或已移出")
	}
	return nil
}

func cancelQualitySchedule(ctx context.Context, tx *sql.Tx, ids []int64, cancelSent bool, reason string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE wayvia_quality_runs SET state='cancelled',finished_at=clock_timestamp(),reason=$2
		WHERE account_id=ANY($1) AND source='scheduled' AND state IN ('queued','running') AND started_at IS NULL`, pq.Array(ids), reason); err != nil {
		return err
	}
	if cancelSent {
		_, err := tx.ExecContext(ctx, `UPDATE wayvia_quality_runs SET cancel_requested=TRUE
			WHERE account_id=ANY($1) AND source='scheduled' AND state='running'`, pq.Array(ids))
		return err
	}
	return nil
}

func (s *WayviaQualityService) RemoveAccounts(ctx context.Context, ids []int64) error {
	ids, err := qualityIDs(ids, qualityBatchLimit)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockQualityAccounts(ctx, tx, ids); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE wayvia_quality_accounts qa SET removed_at=clock_timestamp(),enabled=FALSE,
		next_at=NULL,version=version+1,pause_reason='',account_name=COALESCE(
		(SELECT a.name FROM accounts a WHERE a.id=qa.account_id),qa.account_name)
		WHERE account_id=ANY($1)`, pq.Array(ids)); err != nil {
		return err
	}
	if err := cancelQualitySchedule(ctx, tx, ids, true, "账号已移出检测列表"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE wayvia_quality_runs SET state='cancelled',finished_at=clock_timestamp(),reason='账号已移出检测列表'
		WHERE account_id=ANY($1) AND source='manual' AND state IN ('queued','running') AND started_at IS NULL`, pq.Array(ids)); err != nil {
		return err
	}
	return tx.Commit()
}

func validateQualitySelection(in *QualitySelection) error {
	var err error
	if in.AccountIDs, err = qualityIDs(in.AccountIDs, qualityBatchLimit); err != nil {
		return err
	}
	if in.QuestionIDs, err = qualityIDs(in.QuestionIDs, qualityQuestionLimit); err != nil {
		return err
	}
	in.Model, in.Effort = strings.TrimSpace(in.Model), strings.TrimSpace(in.Effort)
	if in.Model == "" || len(in.Model) > 200 || len(in.Effort) > 20 ||
		len(in.AccountIDs)*len(in.QuestionIDs) > qualityBatchLimit {
		return qualityInvalid("请选择模型，单批检测请求数最多为 100")
	}
	return nil
}

type QualityPreview struct {
	Targets      []qualityTarget `json:"targets"`
	RequestCount int             `json:"request_count"`
	NextAt       *time.Time      `json:"next_at,omitempty"`
}

func (s *WayviaQualityService) Preview(ctx context.Context, in QualitySchedule, scheduled bool) (QualityPreview, error) {
	var out QualityPreview
	var err error
	if scheduled && !in.Enabled {
		if in.AccountIDs, err = qualityIDs(in.AccountIDs, qualityBatchLimit); err != nil {
			return out, err
		}
	} else {
		if err := validateQualitySelection(&in.QualitySelection); err != nil {
			return out, err
		}
		if _, err := qualityQuestions(ctx, s.db, in.QuestionIDs, false); err != nil {
			return out, err
		}
	}
	out.Targets, err = s.loadTargets(ctx, in.AccountIDs, in.Model, in.Effort, !scheduled)
	if err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT account_id FROM wayvia_quality_accounts
		WHERE account_id=ANY($1) AND removed_at IS NULL`, pq.Array(in.AccountIDs))
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	included := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return out, err
		}
		included[id] = true
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for i := range out.Targets {
		target := &out.Targets[i]
		if !included[target.AccountID] {
			target.Reason = "账号已移出或尚未加入检测列表"
		} else if scheduled && !in.Enabled {
			target.Reason = ""
		} else if target.Reason == "" {
			out.RequestCount += len(in.QuestionIDs)
		}
	}
	if scheduled && in.Enabled {
		if err := validateQualityInterval(in); err != nil {
			return out, err
		}
		next := time.Now().Add(time.Duration(in.IntervalMinutes) * time.Minute)
		out.NextAt = &next
	}
	return out, nil
}

func validateQualityInterval(in QualitySchedule) error {
	switch in.IntervalOption {
	case "5", "10", "15", "30", "60", "360":
		if strconv.Itoa(in.IntervalMinutes) == in.IntervalOption {
			return nil
		}
	case "custom":
		if in.IntervalMinutes >= 1 && in.IntervalMinutes <= 525600 {
			return nil
		}
	}
	return qualityInvalid("请选择检测间隔，自定义范围为 1 至 525600 分钟")
}

func (s *WayviaQualityService) SaveSchedule(ctx context.Context, in QualitySchedule) error {
	if in.Enabled {
		if err := validateQualitySelection(&in.QualitySelection); err != nil {
			return err
		}
		if err := validateQualityInterval(in); err != nil {
			return err
		}
		targets, err := s.loadTargets(ctx, in.AccountIDs, in.Model, in.Effort, false)
		if err != nil {
			return err
		}
		for _, target := range targets {
			if target.Reason != "" {
				return qualityInvalid(target.Name + " " + target.Reason)
			}
		}
	}
	ids, err := qualityIDs(in.AccountIDs, qualityBatchLimit)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockQualityAccounts(ctx, tx, ids); err != nil {
		return err
	}
	if in.Enabled {
		if _, err := qualityQuestions(ctx, tx, in.QuestionIDs, true); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE wayvia_quality_accounts SET enabled=TRUE,interval_minutes=$2,interval_option=$3,
			question_ids=$4,model=$5,effort=$6,version=version+1,next_at=clock_timestamp()+$2::int*interval '1 minute',pause_reason=''
			WHERE account_id=ANY($1)`, pq.Array(ids), in.IntervalMinutes, in.IntervalOption, pq.Array(in.QuestionIDs), in.Model, in.Effort)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE wayvia_quality_accounts SET enabled=FALSE,next_at=NULL,version=version+1,pause_reason=''
			WHERE account_id=ANY($1)`, pq.Array(ids))
	}
	if err != nil {
		return err
	}
	if err := cancelQualitySchedule(ctx, tx, ids, !in.Enabled, "定时设置已变更"); err != nil {
		return err
	}
	return tx.Commit()
}

type QualityBatch struct {
	ID           uuid.UUID `json:"id"`
	RequestCount int       `json:"request_count"`
}

func (s *WayviaQualityService) Submit(ctx context.Context, requester int64, batchID uuid.UUID, in QualitySelection) (QualityBatch, error) {
	out := QualityBatch{ID: batchID}
	if batchID == uuid.Nil || requester < 1 {
		return out, qualityInvalid("缺少有效的检测提交凭据")
	}
	readExisting := func(db qualityDB) error {
		return db.QueryRowContext(ctx, `SELECT count(r.id) FROM wayvia_quality_batches b
			LEFT JOIN wayvia_quality_runs r ON r.batch_id=b.id WHERE b.id=$1 AND b.submitted_by=$2 GROUP BY b.id`,
			batchID, requester).Scan(&out.RequestCount)
	}
	if err := readExisting(s.db); !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err := validateQualitySelection(&in); err != nil {
		return out, err
	}
	targets, err := s.loadTargets(ctx, in.AccountIDs, in.Model, in.Effort, true)
	if err != nil {
		return out, err
	}
	for _, target := range targets {
		if target.Reason != "" {
			return out, qualityInvalid(target.Name + " " + target.Reason)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	var submitted time.Time
	err = tx.QueryRowContext(ctx, `INSERT INTO wayvia_quality_batches (id,worker_id,submitted_by) VALUES ($1,$2,$3)
		ON CONFLICT (id) DO NOTHING RETURNING submitted_at`, batchID, s.instance, requester).Scan(&submitted)
	if errors.Is(err, sql.ErrNoRows) {
		if err := readExisting(tx); errors.Is(err, sql.ErrNoRows) {
			return out, qualityInvalid("提交标识已被使用")
		} else {
			return out, err
		}
	}
	if err != nil {
		return out, err
	}
	if err := lockQualityAccounts(ctx, tx, in.AccountIDs); err != nil {
		return out, err
	}
	questions, err := qualityQuestions(ctx, tx, in.QuestionIDs, true)
	if err != nil {
		return out, err
	}
	if err := insertQualityRuns(ctx, tx, batchID, submitted, in, targets, questions, "manual"); err != nil {
		return out, err
	}
	out.RequestCount = len(targets) * len(questions)
	return out, tx.Commit()
}

func insertQualityRuns(ctx context.Context, tx *sql.Tx, id uuid.UUID, submitted time.Time, in QualitySelection, targets []qualityTarget, questions []QualityQuestion, source string) error {
	for _, q := range questions {
		snapshot, err := json.Marshal(q)
		if err != nil {
			return err
		}
		for _, target := range targets {
			if _, err := tx.ExecContext(ctx, `INSERT INTO wayvia_quality_runs
				(batch_id,account_id,account_name,credential_key,question_id,question_snapshot,model,upstream_model,effort,source,submitted_at)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, target.AccountID, target.Name, target.key,
				q.ID, string(snapshot), in.Model, target.UpstreamModel, in.Effort, source, submitted); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *WayviaQualityService) CancelBatch(ctx context.Context, id uuid.UUID) error {
	result, err := s.db.ExecContext(ctx, `UPDATE wayvia_quality_runs SET
		state=CASE WHEN started_at IS NULL THEN 'cancelled' ELSE state END,
		finished_at=CASE WHEN started_at IS NULL THEN clock_timestamp() ELSE finished_at END,
		reason=CASE WHEN started_at IS NULL THEN '批次已停止' ELSE reason END,
		cancel_requested=TRUE WHERE batch_id=$1 AND state IN ('queued','running')`, id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n > 0 {
		return err
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM wayvia_quality_batches WHERE id=$1)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return qualityMissing
	}
	return nil
}

func (s *WayviaQualityService) Models(ctx context.Context, id int64) ([]string, error) {
	a, err := s.tester.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if reason := qualityAccountReason(a, false); reason != "" {
		return nil, qualityInvalid(reason)
	}
	var models []string
	for model := range a.GetModelMapping() {
		if strings.Contains(model, "*") {
			continue
		}
		if s.target(a, id, model, "", false).Reason == "" {
			models = append(models, model)
		}
	}
	if upstream, err := s.tester.FetchOpenAIAccountModels(ctx, a); err == nil && len(upstream) > 0 {
		for _, model := range upstream {
			if s.target(a, id, model.ID, "", false).Reason == "" {
				models = append(models, model.ID)
			}
		}
	} else if len(models) == 0 {
		for _, model := range openai.DefaultModels {
			if s.target(a, id, model.ID, "", false).Reason == "" {
				models = append(models, model.ID)
			}
		}
	}
	slices.Sort(models)
	return slices.Compact(models), nil
}
