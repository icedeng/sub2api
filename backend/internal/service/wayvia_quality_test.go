package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestQualityGrade(t *testing.T) {
	number := QualityQuestion{Method: "number", Expected: "21"}
	tests := []struct {
		question        QualityQuestion
		answer, verdict string
	}{
		{number, "推导涉及 33 和 21。\n**最终答案：21 颗**", "pass"},
		{number, "推导涉及 21。\n最终答案：29", "fail"},
		{number, "最终答案：21\n最终答案：29", "unknown"},
		{number, "答案不是 21，而是 29。", "unknown"},
		{number, "21.5", "fail"},
		{number, "> 最终答案：21", "unknown"},
		{QualityQuestion{Method: "json", Expected: `{"answer":42,"unit":"items"}`}, `{"unit":"items","answer":42}`, "pass"},
		{QualityQuestion{Method: "json", Expected: `{"answer":42}`}, `{"answer":4.2e1}`, "pass"},
		{QualityQuestion{Method: "json", Expected: `{"answer":42}`}, `{"answer":"42"}`, "fail"},
		{QualityQuestion{Method: "json", Expected: `{"answer":42}`}, `{"answer":5,"answer":42}`, "unknown"},
		{QualityQuestion{Method: "manual"}, "<svg/>", "pending"},
	}
	for _, tc := range tests {
		t.Run(tc.answer, func(t *testing.T) {
			verdict, _, _ := gradeQuality(tc.question, tc.answer)
			require.Equal(t, tc.verdict, verdict)
		})
	}
}

func TestQualityReplyCompletion(t *testing.T) {
	delta := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"21\"}\n\n"
	completed := "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"output_tokens\":2}}}\n\n"
	result, err := readQualityReply(strings.NewReader(delta+completed), false, false)
	require.NoError(t, err)
	require.Equal(t, "21", result.output)
	require.JSONEq(t, `{"output_tokens":2}`, string(result.usage))
	result, err = readQualityReply(strings.NewReader(delta+"data: [DONE]\n"), false, false)
	require.Error(t, err)
	require.Equal(t, "21", result.output)
	chat := "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"21\"},\"finish_reason\":\"length\"}]}\n\n"
	result, err = readQualityReply(strings.NewReader(chat), true, false)
	require.Error(t, err)
	require.Equal(t, "21", result.output)
	kind, _ := qualityRequestError(context.Background(), err)
	require.Equal(t, "truncated", kind)
	oversized := strings.Replace(delta, "21", strings.Repeat("a", qualityMaxOutput+10), 1)
	result, err = readQualityReply(strings.NewReader(oversized+completed), false, false)
	require.Error(t, err)
	require.Len(t, result.output, qualityMaxOutput)
}

type qualityTestAccountRepo struct {
	AccountRepository
	account *Account
}

func (r qualityTestAccountRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r qualityTestAccountRepo) GetByIDs(context.Context, []int64) ([]*Account, error) {
	return []*Account{r.account}, nil
}

type qualityTestTransport struct {
	HTTPUpstream
	requests int
}

func (p *qualityTestTransport) DoWithTLS(req *http.Request, _ string, accountID int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	p.requests++
	if accountID != 1 || req.Header.Get("Authorization") != "Bearer fake-quality-test" {
		return &http.Response{StatusCode: 401, Body: http.NoBody}, nil
	}
	text := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"21\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(text))}, nil
}

func TestQualityPostgresWorkflow(t *testing.T) {
	dsn := os.Getenv("WAYVIA_QUALITY_TEST_DSN")
	if dsn == "" {
		t.Skip("set WAYVIA_QUALITY_TEST_DSN to an isolated test PostgreSQL instance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	root, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer root.Close()
	schema := "quality_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = root.ExecContext(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer root.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	for _, file := range []string{"001_init.sql", "005_schema_parity.sql", "253_wayvia_account_quality.sql"} {
		body, err := os.ReadFile("../../migrations/" + file)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, string(body))
		require.NoError(t, err, file)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO accounts (id,name,platform,type) VALUES (1,'quality test','openai','apikey')`)
	require.NoError(t, err)
	transport := &qualityTestTransport{}
	account := &Account{ID: 1, Name: "quality test", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "fake-quality-test"}}
	tester := &AccountTestService{accountRepo: qualityTestAccountRepo{account: account}, httpUpstream: transport,
		cfg: &config.Config{}}
	s := newWayviaQualityService(db, tester, nil, "test-only")
	started := time.Now().Add(-time.Minute)
	_, err = db.ExecContext(ctx, `INSERT INTO wayvia_quality_workers (id,started_at,heartbeat_at) VALUES ($1,$2,NOW())`, s.instance, started)
	require.NoError(t, err)

	questions, err := s.Questions(ctx)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(questions), 8)
	require.NoError(t, s.AddAccounts(ctx, []int64{1}))
	sel := QualitySelection{AccountIDs: []int64{1}, QuestionIDs: []int64{questions[0].ID}, Model: "gpt-5.4"}
	batch := uuid.New()
	first, err := s.Submit(ctx, 1, batch, sel)
	require.NoError(t, err)
	again, err := s.Submit(ctx, 1, batch, sel)
	require.NoError(t, err)
	require.Equal(t, first, again)
	job, err := s.claimQuality(ctx)
	require.NoError(t, err)
	require.NotNil(t, job)

	second, err := s.Submit(ctx, 1, uuid.New(), sel)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, second.ID)
	blocked, err := s.claimQuality(ctx)
	require.NoError(t, err)
	require.Nil(t, blocked, "do not run two tests against the same credential")
	s.executeQuality(ctx, job)
	require.Equal(t, 1, transport.requests)
	older, err := s.Run(ctx, job.id)
	require.NoError(t, err)
	require.Contains(t, string(older), `"verdict": "pass"`)

	rows, count, err := s.QualityAccountRows(ctx, QualityFilter{Page: 1, Size: 10}, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	var latest struct {
		Latest struct {
			BatchID uuid.UUID `json:"batch_id"`
		} `json:"latest"`
	}
	require.NoError(t, json.Unmarshal(rows[0], &latest))
	require.Equal(t, second.ID, latest.Latest.BatchID)
	require.NoError(t, s.CancelBatch(ctx, second.ID))

	schedule := QualitySchedule{QualitySelection: sel, Enabled: true, IntervalMinutes: 5, IntervalOption: "5"}
	require.NoError(t, s.SaveSchedule(ctx, schedule))
	_, err = db.ExecContext(ctx, `UPDATE wayvia_quality_accounts SET next_at=clock_timestamp()-interval '1 second' WHERE account_id=1`)
	require.NoError(t, err)
	due, err := s.dispatchDueQuality(ctx, started)
	require.NoError(t, err)
	require.True(t, due)
	due, err = s.dispatchDueQuality(ctx, started)
	require.NoError(t, err)
	require.False(t, due)
	scheduled, err := s.claimQuality(ctx)
	require.NoError(t, err)
	require.NotNil(t, scheduled)
	require.Equal(t, "scheduled", scheduled.source)
	schedule.Enabled = false
	require.NoError(t, s.SaveSchedule(ctx, schedule))
	s.executeQuality(ctx, scheduled)
	require.Equal(t, 1, transport.requests, "a closed schedule cannot send a claimed pending job")
	record, err := s.Run(ctx, scheduled.id)
	require.NoError(t, err)
	require.Contains(t, string(record), `"state": "cancelled"`)

	schedule.Enabled = true
	require.NoError(t, s.SaveSchedule(ctx, schedule))
	_, err = db.ExecContext(ctx, `UPDATE wayvia_quality_accounts SET next_at=clock_timestamp()-interval '15 minutes' WHERE account_id=1`)
	require.NoError(t, err)
	due, err = s.dispatchDueQuality(ctx, started)
	require.NoError(t, err)
	require.True(t, due, "missed schedule should advance")
	var scheduledCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM wayvia_quality_batches WHERE planned_at IS NOT NULL`).Scan(&scheduledCount))
	require.Equal(t, 1, scheduledCount, "no new batch for a missed schedule")
	_, err = db.ExecContext(ctx, `UPDATE wayvia_quality_accounts SET next_at=clock_timestamp()-interval '1 second' WHERE account_id=1`)
	require.NoError(t, err)
	other := newWayviaQualityService(db, tester, nil, "test-only")
	var dispatch sync.WaitGroup
	results := make(chan bool, 2)
	errs := make(chan error, 2)
	for _, runner := range []*WayviaQualityService{s, other} {
		dispatch.Go(func() {
			due, err := runner.dispatchDueQuality(ctx, started)
			results <- due
			errs <- err
		})
	}
	dispatch.Wait()
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	require.NotEqual(t, <-results, <-results, "exactly one instance should claim the due schedule")
	_, err = db.ExecContext(ctx, `UPDATE wayvia_quality_accounts SET next_at=clock_timestamp()-interval '1 second' WHERE account_id=1`)
	require.NoError(t, err)
	due, err = s.dispatchDueQuality(ctx, started)
	require.NoError(t, err)
	require.True(t, due, "overlapping schedule should advance without adding a batch")
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM wayvia_quality_batches WHERE planned_at IS NOT NULL`).Scan(&scheduledCount))
	require.Equal(t, 2, scheduledCount)

	require.NoError(t, s.DeleteQuestion(ctx, questions[0].ID))
	history, count, err := s.History(ctx, 1, QualityFilter{Page: 1, Size: 10})
	require.NoError(t, err)
	require.EqualValues(t, 4, count)
	require.Len(t, history, 4)
	require.Contains(t, string(history[3]), questions[0].Name)
	require.NoError(t, s.RemoveAccounts(ctx, []int64{1}))
	_, count, err = s.QualityAccountRows(ctx, QualityFilter{Page: 1, Size: 10, Scope: "removed"}, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}
