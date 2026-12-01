package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
)

var qualityMissing = infraerrors.NotFound("QUALITY_NOT_FOUND", "检测记录或配置不存在")
var qualityQuestionsUnavailable = infraerrors.BadRequest("QUALITY_QUESTIONS_UNAVAILABLE", "所选题目已停用或删除，请重新选择")

func qualityInvalid(message string) error { return infraerrors.BadRequest("QUALITY_INVALID", message) }

type QualityQuestion struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Kind         string    `json:"kind"`
	Prompt       string    `json:"prompt"`
	Instructions string    `json:"instructions"`
	Method       string    `json:"method"`
	Expected     string    `json:"expected"`
	Source       string    `json:"source"`
	Notes        string    `json:"notes"`
	Enabled      bool      `json:"enabled"`
	Version      int64     `json:"version"`
	UpdatedAt    time.Time `json:"updated_at"`
}

const qualityQuestionFields = `id,name,kind,prompt,instructions,method,expected,source,notes,enabled,version,updated_at`

func scanQualityQuestion(row interface{ Scan(...any) error }) (QualityQuestion, error) {
	var q QualityQuestion
	err := row.Scan(&q.ID, &q.Name, &q.Kind, &q.Prompt, &q.Instructions, &q.Method, &q.Expected,
		&q.Source, &q.Notes, &q.Enabled, &q.Version, &q.UpdatedAt)
	return q, err
}

func (s *WayviaQualityService) Questions(ctx context.Context) ([]QualityQuestion, error) {
	return qualityQuestions(ctx, s.db, nil, false)
}

func qualityQuestions(ctx context.Context, db qualityDB, ids []int64, lock bool) ([]QualityQuestion, error) {
	query := `SELECT ` + qualityQuestionFields + ` FROM wayvia_quality_questions`
	var args []any
	if ids != nil {
		query += ` WHERE id=ANY($1) AND enabled`
		args = append(args, pq.Array(ids))
	}
	query += ` ORDER BY id`
	if lock {
		query += ` FOR SHARE`
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []QualityQuestion{}
	for rows.Next() {
		q, err := scanQualityQuestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if ids != nil && len(out) != len(ids) {
		return nil, qualityQuestionsUnavailable
	}
	return out, nil
}

func (s *WayviaQualityService) SaveQuestion(ctx context.Context, id int64, q QualityQuestion) (QualityQuestion, error) {
	q.Name, q.Kind, q.Expected = strings.TrimSpace(q.Name), strings.TrimSpace(q.Kind), strings.TrimSpace(q.Expected)
	if q.Name == "" || q.Kind == "" || strings.TrimSpace(q.Prompt) == "" ||
		len(q.Name) > 240 || len(q.Kind) > 120 || len(q.Prompt) > 24000 || len(q.Instructions) > 4000 ||
		len(q.Expected) > 8000 || len(q.Source) > 400 || len(q.Notes) > 2000 {
		return q, qualityInvalid("请填写题目名称、类型和题面，并检查字段长度")
	}
	if q.Source = strings.TrimSpace(q.Source); q.Source == "" {
		q.Source = "自定义"
	}
	switch q.Method {
	case "number":
		if _, ok := qualityNumber(q.Expected); !ok {
			return q, qualityInvalid("请填写有效的数值标准答案")
		}
	case "text":
		if q.Expected == "" {
			return q, qualityInvalid("请填写文本标准答案")
		}
	case "json":
		if _, err := qualityJSON(q.Expected); err != nil {
			return q, qualityInvalid("请填写有效且无重复字段的 JSON 标准答案")
		}
	case "manual":
	default:
		return q, qualityInvalid("无效的判定方式")
	}
	args := []any{q.Name, q.Kind, q.Prompt, q.Instructions, q.Method, q.Expected, q.Source, q.Notes, q.Enabled}
	query := `INSERT INTO wayvia_quality_questions (name,kind,prompt,instructions,method,expected,source,notes,enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`
	if id > 0 {
		query = `UPDATE wayvia_quality_questions SET name=$1,kind=$2,prompt=$3,instructions=$4,method=$5,
			expected=$6,source=$7,notes=$8,enabled=$9,version=version+1,updated_at=NOW() WHERE id=$10`
		args = append(args, id)
	}
	result, err := scanQualityQuestion(s.db.QueryRowContext(ctx, query+` RETURNING `+qualityQuestionFields, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return result, qualityMissing
	}
	return result, err
}

func (s *WayviaQualityService) DeleteQuestion(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM wayvia_quality_questions WHERE id=$1`, id)
	return qualityAffected(result, err)
}

var (
	qualitySlot = regexp.MustCompile(`(?im)^[ \t]*(?:最终答案|答案|final answer|answer)[ \t]*[:：][ \t]*(.*)$`)
	qualityNum  = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:/[0-9]+)?$`)
)

func qualityNumber(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	if len(s) > 128 || !qualityNum.MatchString(s) {
		return nil, false
	}
	return new(big.Rat).SetString(s)
}

func qualityJSON(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		if depth > 100 {
			return nil, errors.New("JSON nesting limit")
		}
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch token {
		case json.Delim('{'):
			obj := map[string]any{}
			for dec.More() {
				keyToken, err := dec.Token()
				key, ok := keyToken.(string)
				if err != nil || !ok {
					return nil, errors.New("invalid object key")
				}
				if _, exists := obj[key]; exists {
					return nil, errors.New("duplicate object key")
				}
				obj[key], err = read(depth + 1)
				if err != nil {
					return nil, err
				}
			}
			_, err := dec.Token()
			return obj, err
		case json.Delim('['):
			items := []any{}
			for dec.More() {
				item, err := read(depth + 1)
				if err != nil {
					return nil, err
				}
				items = append(items, item)
			}
			_, err := dec.Token()
			return items, err
		default:
			// JSON numbers share one type. Compare bounded decimals without float64 rounding.
			if number, ok := token.(json.Number); ok && len(number) <= 128 {
				raw := number.String()
				_, exponent, hasExponent := strings.Cut(strings.ToLower(raw), "e")
				n, parseErr := strconv.Atoi(exponent)
				if !hasExponent || parseErr == nil && n >= -4096 && n <= 4096 {
					if value, ok := new(big.Rat).SetString(raw); ok {
						return json.Number(value.RatString()), nil
					}
				}
			}
			return token, nil
		}
	}
	value, err := read(0)
	if err != nil {
		return nil, err
	}
	if _, err = dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected extra JSON content")
	}
	return value, nil
}

func gradeQuality(q QualityQuestion, text string) (verdict, answer, reason string) {
	if q.Method == "manual" {
		return "pending", "", "需要人工查看原始回答"
	}
	unknown := func() (string, string, string) { return "unknown", "", "未找到符合约定且一致的最终答案" }
	result := func(ok bool, value string) (string, string, string) {
		if ok {
			return "pass", value, "最终答案符合标准"
		}
		return "fail", value, "最终答案与标准不符"
	}
	text = strings.TrimSpace(text)
	if q.Method == "json" {
		actual, err := qualityJSON(text)
		expected, expectedErr := qualityJSON(q.Expected)
		if err != nil || expectedErr != nil {
			return unknown()
		}
		return result(reflect.DeepEqual(actual, expected), text)
	}
	var slots []string
	inFence := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if !inFence && !strings.HasPrefix(line, ">") {
			line = strings.NewReplacer("**", "", "__", "").Replace(line)
			if match := qualitySlot.FindStringSubmatch(line); len(match) > 0 {
				slots = append(slots, match[1])
			}
		}
	}
	if len(slots) == 0 && !strings.ContainsAny(text, "\r\n") && !strings.HasPrefix(text, ">") {
		slots = []string{text}
	}
	var normalized string
	match := false
	for _, slot := range slots {
		slot = strings.TrimSpace(strings.Trim(strings.TrimSpace(slot), "`*"))
		if slot == "" {
			return unknown()
		}
		value := slot
		if q.Method == "number" {
			if strings.HasPrefix(slot, `\boxed{`) && strings.HasSuffix(slot, "}") {
				slot = strings.TrimSuffix(strings.TrimPrefix(slot, `\boxed{`), "}")
			}
			slot = strings.TrimRight(slot, "。！!")
			for _, unit := range []string{"个糖果", "颗糖果", "粒糖果", "个", "颗", "粒"} {
				if strings.HasSuffix(slot, unit) {
					slot = strings.TrimSuffix(slot, unit)
					break
				}
			}
			number, ok := qualityNumber(slot)
			expected, valid := qualityNumber(q.Expected)
			if !ok || !valid {
				return unknown()
			}
			value, match = number.RatString(), number.Cmp(expected) == 0
		} else {
			if qualityNum.MatchString(q.Expected) && !qualityNum.MatchString(value) {
				return unknown()
			}
			if len(value) > 8000 {
				return unknown()
			}
			match = value == q.Expected
		}
		if normalized != "" && normalized != value {
			return unknown()
		}
		normalized, answer = value, strings.TrimSpace(slot)
	}
	if normalized == "" {
		return unknown()
	}
	return result(match, answer)
}
