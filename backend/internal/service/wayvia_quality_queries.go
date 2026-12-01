package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

type QualityFilter struct {
	Page, Size                            int
	Search, Scope, Model, Verdict, Source string
}

// The same projection serves the summary and history without loading response bodies.
const qualityRunSummary = `jsonb_build_object(
	'id',r.id,'batch_id',r.batch_id,'account_id',r.account_id,'account_name',r.account_name,
	'question_id',r.question_id,'question_name',r.question_snapshot->>'name','question_version',r.question_snapshot->'version',
	'model',r.model,'upstream_model',r.upstream_model,'effort',r.effort,'source',r.source,'state',r.state,
	'verdict',COALESCE(NULLIF(r.manual_verdict,''),r.verdict),'submitted_at',r.submitted_at,'returned_at',r.returned_at,
	'reason',CASE WHEN r.error_kind='timeout' AND r.started_at IS NULL THEN '发出上游请求前已超时' ELSE r.reason END,
	'error_kind',r.error_kind,'manual_verdict',r.manual_verdict,'manual_note',r.manual_note,
	'duration_ms',CASE WHEN r.started_at IS NOT NULL AND r.finished_at IS NOT NULL
		THEN GREATEST(0,EXTRACT(EPOCH FROM (COALESCE(r.returned_at,r.finished_at)-r.started_at))*1000)::bigint END
)`

func (s *WayviaQualityService) QualityAccountRows(ctx context.Context, f QualityFilter, results bool) ([]json.RawMessage, int64, error) {
	search := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(f.Search, `\`, `\\`), `%`, `\%`), `_`, `\_`)
	join := `LEFT JOIN LATERAL (SELECT ` + qualityRunSummary + ` AS view,r.submitted_at,r.id
		FROM wayvia_quality_runs r WHERE r.account_id=q.account_id ORDER BY r.submitted_at DESC,r.id DESC LIMIT 1) latest ON TRUE`
	if !results {
		join = `LEFT JOIN LATERAL (SELECT NULL::jsonb AS view,NULL::timestamptz AS submitted_at,NULL::bigint AS id) latest ON TRUE`
	}
	order := `COALESCE(a.name,q.account_name),q.account_id`
	if results {
		order = `latest.submitted_at DESC NULLS LAST,latest.id DESC NULLS LAST,q.account_id`
	}
	const projection = `jsonb_build_object('account_id',q.account_id,'name',COALESCE(a.name,q.account_name),
		'platform',COALESCE(a.platform,'openai'),'type',COALESCE(a.type,''),'status',COALESCE(a.status,'deleted'),
		'schedulable',a.schedulable,
		'removed',q.removed_at IS NOT NULL,'deleted',a.id IS NULL,'enabled',q.enabled,'interval_minutes',q.interval_minutes,
		'interval_option',q.interval_option,'question_ids',to_jsonb(q.question_ids),'model',q.model,'effort',q.effort,
		'next_at',q.next_at,'pause_reason',CASE WHEN NOT q.enabled THEN '' WHEN a.id IS NULL THEN '账号已删除'
		WHEN a.status<>'active' OR NOT a.schedulable THEN '账号已停用或暂不可用'
		WHEN EXISTS (SELECT 1 FROM unnest(q.question_ids) i(id) WHERE NOT EXISTS (
			SELECT 1 FROM wayvia_quality_questions x WHERE x.id=i.id AND x.enabled)) THEN '所选题目已停用或删除'
		ELSE q.pause_reason END,
		'groups',COALESCE((SELECT jsonb_agg(g.name ORDER BY g.name) FROM account_groups ag JOIN groups g
			ON g.id=ag.group_id AND g.deleted_at IS NULL WHERE ag.account_id=q.account_id),'[]'::jsonb),
		'latest',latest.view)`
	from := ` FROM wayvia_quality_accounts q LEFT JOIN accounts a ON a.id=q.account_id AND a.deleted_at IS NULL ` + join + `
		WHERE ($1='' OR COALESCE(a.name,q.account_name) ILIKE '%' || $1 || '%')
		AND (CASE $2 WHEN 'all' THEN TRUE WHEN 'removed' THEN q.removed_at IS NOT NULL OR a.id IS NULL
			ELSE q.removed_at IS NULL AND a.id IS NOT NULL END)
		AND ($3='' OR latest.view->>'model'=$3)
		AND ($4='' OR latest.view->>'verdict'=$4)
		AND ($5='' OR latest.view->>'source'=$5)`
	args := []any{search, f.Scope, f.Model, f.Verdict, f.Source}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+projection+from+` ORDER BY `+order+` LIMIT $6 OFFSET $7`,
		append(args, f.Size, (f.Page-1)*f.Size)...)
	if err != nil {
		return nil, 0, err
	}
	items, err := scanQualityJSONRows(rows)
	return items, total, err
}

func scanQualityJSONRows(rows *sql.Rows) ([]json.RawMessage, error) {
	defer func() { _ = rows.Close() }()
	out := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(raw))
	}
	return out, rows.Err()
}

func (s *WayviaQualityService) History(ctx context.Context, id int64, f QualityFilter) ([]json.RawMessage, int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM wayvia_quality_runs WHERE account_id=$1`, id).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+qualityRunSummary+` FROM wayvia_quality_runs r
		WHERE r.account_id=$1 ORDER BY r.submitted_at DESC,r.id DESC LIMIT $2 OFFSET $3`, id, f.Size, (f.Page-1)*f.Size)
	if err != nil {
		return nil, 0, err
	}
	items, err := scanQualityJSONRows(rows)
	return items, total, err
}

func (s *WayviaQualityService) Run(ctx context.Context, id int64) (json.RawMessage, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT `+qualityRunSummary+` || jsonb_build_object(
		'question',r.question_snapshot,'started_at',r.started_at,'finished_at',r.finished_at,'planned_at',b.planned_at,
		'answer',r.answer,'output',r.output,'usage',r.usage,'auto_verdict',r.verdict,
		'manual_by',r.manual_by,'manual_at',r.manual_at,'manual_name',COALESCE(u.email,''))
		FROM wayvia_quality_runs r JOIN wayvia_quality_batches b ON b.id=r.batch_id
		LEFT JOIN users u ON u.id=r.manual_by WHERE r.id=$1`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, qualityMissing
	}
	return raw, err
}

func (s *WayviaQualityService) Review(ctx context.Context, id, reviewer int64, verdict, note string) error {
	if reviewer <= 0 || verdict != "pass" && verdict != "fail" || len(note) > 2000 {
		return qualityInvalid("请选择人工判定结果，并检查备注长度")
	}
	result, err := s.db.ExecContext(ctx, `UPDATE wayvia_quality_runs SET manual_verdict=$2,manual_note=$3,
		manual_by=$4,manual_at=clock_timestamp() WHERE id=$1 AND state='completed' AND verdict='pending'`,
		id, verdict, strings.TrimSpace(note), reviewer)
	return qualityAffected(result, err)
}

func (s *WayviaQualityService) Info() map[string]any {
	return map[string]any{"timezone": timezone.Location().String()}
}
