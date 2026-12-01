package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

const (
	qualityTick         = 2 * time.Second
	qualityTimeout      = 2 * time.Minute
	qualityQueueTimeout = 10 * time.Minute
)

func (s *WayviaQualityService) Start() {
	if s == nil {
		return
	}
	s.startOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel = cancel
		go s.loop(ctx)
	})
}

func (s *WayviaQualityService) Stop() {
	if s == nil || s.cancel == nil {
		return
	}
	s.cancel()
	select {
	case <-s.done:
	case <-time.After(6 * time.Second):
	}
}

func (s *WayviaQualityService) loop(ctx context.Context) {
	defer close(s.done)
	var workers sync.WaitGroup
	defer func() {
		workers.Wait()
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = s.db.ExecContext(cleanup, `UPDATE wayvia_quality_runs r SET state='failed',error_kind='interrupted',
			reason='检测进程已停止，任务中断',finished_at=clock_timestamp()
			FROM wayvia_quality_batches b WHERE r.batch_id=b.id AND b.worker_id=$1 AND r.state IN ('queued','running')`, s.instance)
		_, _ = s.db.ExecContext(cleanup, `DELETE FROM wayvia_quality_workers WHERE id=$1`, s.instance)
	}()
	ticker := time.NewTicker(qualityTick)
	defer ticker.Stop()
	slots := make(chan struct{}, 4)
	started := time.Now()
	for ctx.Err() == nil {
		tickCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		if err := s.qualityTick(tickCtx, ctx, started, slots, &workers); err != nil && ctx.Err() == nil {
			logger.LegacyPrintf("service.wayvia_quality", "检测调度失败: %v", err)
		}
		cancel()
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

func (s *WayviaQualityService) sweepQuality(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE wayvia_quality_runs r SET state='failed',error_kind='interrupted',
		reason='检测进程已停止，任务中断',finished_at=clock_timestamp()
		FROM wayvia_quality_batches b WHERE r.batch_id=b.id AND r.state IN ('queued','running')
		AND (r.claimed_at<clock_timestamp()-interval '150 seconds' OR (
			(b.submitted_at < clock_timestamp()-interval '30 seconds' OR r.started_at IS NOT NULL)
			AND NOT EXISTS (SELECT 1 FROM wayvia_quality_workers w WHERE w.id=b.worker_id
				AND w.heartbeat_at>clock_timestamp()-interval '30 seconds')))`)
	return err
}

func (s *WayviaQualityService) qualityTick(ctx, execution context.Context, started time.Time, slots chan struct{}, workers *sync.WaitGroup) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO wayvia_quality_workers (id,started_at,heartbeat_at)
		VALUES ($1,$2,clock_timestamp()) ON CONFLICT (id) DO UPDATE SET heartbeat_at=EXCLUDED.heartbeat_at`, s.instance, started); err != nil {
		return err
	}
	if err := s.sweepQuality(ctx); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM wayvia_quality_workers WHERE heartbeat_at<clock_timestamp()-interval '1 day'`); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE wayvia_quality_runs r SET state='failed',error_kind='queue_timeout',
		reason='等待检测并发超时',finished_at=clock_timestamp()
		FROM wayvia_quality_batches b WHERE r.batch_id=b.id AND b.worker_id=$1 AND r.state='queued'
		AND r.submitted_at<clock_timestamp()-$2::int*interval '1 second'`, s.instance, int(qualityQueueTimeout.Seconds())); err != nil {
		return err
	}
	for range 24 {
		due, err := s.dispatchDueQuality(ctx, started)
		if err != nil {
			return err
		}
		if !due {
			break
		}
	}
	for len(slots) < cap(slots) {
		run, err := s.claimQuality(ctx)
		if err != nil || run == nil {
			return err
		}
		slots <- struct{}{}
		workers.Go(func() {
			defer func() { <-slots }()
			s.executeQuality(execution, run)
		})
	}
	return nil
}

func (s *WayviaQualityService) dispatchDueQuality(ctx context.Context, started time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var id, version int64
	var planned, now time.Time
	var in QualitySelection
	var interval int
	err = tx.QueryRowContext(ctx, `SELECT q.account_id,q.version,q.next_at,clock_timestamp(),q.interval_minutes,q.question_ids,q.model,q.effort
		FROM wayvia_quality_accounts q WHERE q.enabled AND q.removed_at IS NULL AND q.next_at<=clock_timestamp()
		AND (q.next_at >= $1 OR NOT EXISTS (SELECT 1 FROM wayvia_quality_workers w
			WHERE w.started_at<=q.next_at AND w.heartbeat_at>clock_timestamp()-interval '30 seconds'))
		ORDER BY q.next_at,q.account_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED`, started).
		Scan(&id, &version, &planned, &now, &interval, pq.Array(&in.QuestionIDs), &in.Model, &in.Effort)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	step := time.Duration(interval) * time.Minute
	next := planned.Add((now.Sub(planned)/step + 1) * step)
	in.AccountIDs = []int64{id}
	var pause string
	targets, err := s.loadTargets(ctx, in.AccountIDs, in.Model, in.Effort, true)
	if err != nil {
		return false, err
	}
	pause = targets[0].Reason
	var questions []QualityQuestion
	if pause == "" {
		questions, err = qualityQuestions(ctx, tx, in.QuestionIDs, true)
		if errors.Is(err, qualityQuestionsUnavailable) {
			pause = "所选题目已停用或删除，请重新选择"
		} else if err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE wayvia_quality_accounts SET next_at=$2,pause_reason=$3 WHERE account_id=$1`, id, next, pause); err != nil {
		return false, err
	}
	// A freshly started instance advances missed runs without replaying them.
	if pause != "" || planned.Before(started) || now.Sub(planned) > 30*time.Second {
		return true, tx.Commit()
	}
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM wayvia_quality_runs
		WHERE account_id=$1 AND source='scheduled' AND state IN ('queued','running'))`, id).Scan(&active); err != nil {
		return false, err
	}
	if active {
		return true, tx.Commit()
	}
	batchID := uuid.New()
	var submitted time.Time
	err = tx.QueryRowContext(ctx, `INSERT INTO wayvia_quality_batches (id,worker_id,account_id,planned_at,config_version)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT (account_id,planned_at,config_version) DO NOTHING RETURNING submitted_at`,
		batchID, s.instance, id, planned, version).Scan(&submitted)
	if errors.Is(err, sql.ErrNoRows) {
		return true, tx.Commit()
	}
	if err != nil {
		return false, err
	}
	if err := insertQualityRuns(ctx, tx, batchID, submitted, in, targets, questions, "scheduled"); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

type qualityJob struct {
	id, accountID                             int64
	version                                   *int64
	key, model, upstreamModel, effort, source string
	question                                  QualityQuestion
}

func (s *WayviaQualityService) claimQuality(ctx context.Context) (*qualityJob, error) {
	var run qualityJob
	var question []byte
	// The partial unique index also arbitrates concurrent claims by other instances.
	err := s.db.QueryRowContext(ctx, `WITH candidate AS (
		SELECT r.id FROM wayvia_quality_runs r JOIN wayvia_quality_batches b ON b.id=r.batch_id
		WHERE b.worker_id=$1 AND r.state='queued' AND NOT EXISTS (
			SELECT 1 FROM wayvia_quality_runs active WHERE active.credential_key=r.credential_key AND active.state='running')
		ORDER BY r.submitted_at,r.id LIMIT 1 FOR UPDATE OF r SKIP LOCKED
	) UPDATE wayvia_quality_runs r SET state='running',claimed_at=clock_timestamp() FROM candidate c,wayvia_quality_batches b
	WHERE r.id=c.id AND b.id=r.batch_id RETURNING r.id,r.account_id,b.config_version,r.credential_key,
	r.model,r.upstream_model,r.effort,r.source,r.question_snapshot`, s.instance).
		Scan(&run.id, &run.accountID, &run.version, &run.key, &run.model, &run.upstreamModel, &run.effort, &run.source, &question)
	var pgErr *pq.Error
	if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.Constraint == "wayvia_quality_running_credential_idx") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(question, &run.question); err != nil {
		s.finishQuality(run.id, "failed", "invalid_snapshot", "题目快照无法读取", qualityReply{}, nil)
		return nil, err
	}
	return &run, nil
}

func (s *WayviaQualityService) authorizeQualitySend(ctx context.Context, run *qualityJob) (time.Time, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var enabled bool
	var version int64
	var questions []int64
	err = tx.QueryRowContext(ctx, `SELECT enabled,version,question_ids FROM wayvia_quality_accounts
		WHERE account_id=$1 AND removed_at IS NULL FOR UPDATE`, run.accountID).Scan(&enabled, &version, pq.Array(&questions))
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, qualityMissing
	}
	if err != nil {
		return time.Time{}, err
	}
	if run.version != nil {
		if !enabled || version != *run.version {
			return time.Time{}, qualityMissing
		}
		if _, err := qualityQuestions(ctx, tx, questions, true); err != nil {
			return time.Time{}, err
		}
	}
	var started time.Time
	err = tx.QueryRowContext(ctx, `UPDATE wayvia_quality_runs r SET started_at=clock_timestamp()
		WHERE id=$1 AND state='running' AND NOT cancel_requested AND EXISTS (
		SELECT 1 FROM accounts a WHERE a.id=r.account_id AND a.deleted_at IS NULL AND a.status='active' AND a.schedulable)
		AND EXISTS (SELECT 1 FROM wayvia_quality_workers w WHERE w.id=$2 AND w.heartbeat_at>clock_timestamp()-interval '30 seconds')
		RETURNING started_at`, run.id, s.instance).Scan(&started)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, qualityMissing
	}
	if err != nil {
		return time.Time{}, err
	}
	return started, tx.Commit()
}

func (s *WayviaQualityService) executeQuality(parent context.Context, run *qualityJob) {
	ctx, cancel := context.WithTimeout(parent, qualityTimeout)
	defer cancel()
	go s.watchQualityCancel(ctx, cancel, run.id)
	fail := func(err error, reply qualityReply) {
		kind, reason := qualityRequestError(ctx, err)
		state := "failed"
		if parent.Err() != nil {
			kind, reason = "interrupted", "检测进程已停止，任务中断"
		} else if kind == "cancelled" {
			state = "cancelled"
		}
		s.finishQuality(run.id, state, kind, reason, reply, nil)
	}
	loadAccount := func() (*Account, error) {
		a, err := s.tester.accountRepo.GetByID(ctx, run.accountID)
		if err != nil {
			return nil, qualityFailure{"account", "无法读取检测账号"}
		}
		target := s.target(a, run.accountID, run.model, run.effort, true)
		if target.Reason != "" {
			return nil, qualityFailure{"cancelled", target.Reason}
		}
		if target.key != run.key || target.UpstreamModel != run.upstreamModel {
			return nil, qualityFailure{"cancelled", "账号凭据或模型映射已变化，请重新提交"}
		}
		return a, nil
	}
	a, err := loadAccount()
	if err != nil {
		fail(err, qualityReply{})
		return
	}
	if s.concurrency != nil {
		for {
			slot, err := s.concurrency.AcquireAccountSlot(ctx, a.ID, a.Concurrency)
			if err != nil {
				fail(qualityFailure{"concurrency", "无法获取账号可用并发"}, qualityReply{})
				return
			}
			if slot.Acquired {
				defer slot.ReleaseFunc()
				break
			}
			select {
			case <-ctx.Done():
				fail(ctx.Err(), qualityReply{})
				return
			case <-time.After(time.Second):
			}
		}
		a, err = loadAccount()
		if err != nil {
			fail(err, qualityReply{})
			return
		}
	}
	reply, err := s.requestQuality(ctx, a, run)
	if err != nil {
		fail(err, reply)
		return
	}
	returned := time.Now()
	s.finishQuality(run.id, "completed", "", "", reply, &returned)
}

func (s *WayviaQualityService) watchQualityCancel(ctx context.Context, cancel context.CancelFunc, id int64) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var active bool
			err := s.db.QueryRowContext(ctx, `SELECT r.state='running' AND NOT r.cancel_requested AND EXISTS (
				SELECT 1 FROM wayvia_quality_workers w WHERE w.id=$2 AND w.heartbeat_at>clock_timestamp()-interval '30 seconds')
				FROM wayvia_quality_runs r WHERE id=$1`, id, s.instance).Scan(&active)
			if err == nil && !active {
				cancel()
				return
			}
		}
	}
}

func (s *WayviaQualityService) finishQuality(id int64, state, category, reason string, reply qualityReply, returned *time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Limit stored text to valid UTF-8 and avoid PostgreSQL's unsupported NUL.
	reply.output = strings.ToValidUTF8(strings.ReplaceAll(reply.output, "\x00", "\uFFFD"), "\uFFFD")
	var verdict, answer string
	if state == "completed" {
		var snapshot []byte
		if err := s.db.QueryRowContext(ctx, `SELECT question_snapshot FROM wayvia_quality_runs WHERE id=$1`, id).Scan(&snapshot); err != nil {
			state, category, reason = "failed", "invalid_snapshot", "题目快照无法读取"
		} else {
			var q QualityQuestion
			if err := json.Unmarshal(snapshot, &q); err != nil {
				state, category, reason = "failed", "invalid_snapshot", "题目快照无法读取"
			} else {
				verdict, answer, reason = gradeQuality(q, reply.output)
			}
		}
	}
	var usage any
	if len(reply.usage) > 0 {
		usage = string(reply.usage)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE wayvia_quality_runs SET state=$2,error_kind=$3,reason=$4,verdict=$5,answer=$6,
		output=$7,usage=$8,returned_at=$9,finished_at=clock_timestamp() WHERE id=$1 AND state='running'`,
		id, state, category, reason, verdict, answer, reply.output, usage, returned)
	if err != nil {
		logger.LegacyPrintf("service.wayvia_quality", "保存检测记录 %d 失败: %v", id, err)
	}
}
