CREATE TABLE wayvia_quality_questions (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    prompt TEXT NOT NULL,
    instructions TEXT NOT NULL DEFAULT '',
    method TEXT NOT NULL CHECK (method IN ('number','text','json','manual')),
    expected TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    version BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seeded by this one-time migration. Editing or deleting a question never reseeds it.
-- Candy wording and the first catalog entries: Copyright 2026 NoonWake.AI (LGPL-3.0-or-later).
WITH candy(prompt) AS (VALUES ($q$在一个黑色的袋子里放有三种口味的糖果，每种糖果有两种不同的形状（圆形和五角星形，不同的形状靠手感可以分辨）。现已知不同口味的糖和不同形状的数量统计如下表。参赛者需要在活动前决定摸出的糖果数目，那么，最少取出多少个糖果才能保证手中同时拥有不同形状的苹果味和桃子味的糖？（同时手中有圆形苹果味匹配五角星桃子味糖果，或者有圆形桃子味匹配五角星苹果味糖果都满足要求）

         苹果味  桃子味  西瓜味
圆形       7       9       8
五角星形   7       6       4$q$))
INSERT INTO wayvia_quality_questions (name,kind,prompt,instructions,method,expected,source,notes)
SELECT '糖果题','数学',prompt,'请独立解答用户的题目。可以先解释推理，最后一行严格使用“最终答案：N”，其中 N 为你的整数答案。','number','21','daQzi/code1024-drool-router@e49ed41b196fc9780a36ca50c8e019a6db465a0b','与其余来源共享题面。' FROM candy
UNION ALL
SELECT '糖果题（只输出答案）','数学',prompt,'请只输出最终答案，不要输出推理过程或其他文字。','number','21','DR-lin-eng/sub2api-no2api@78a85e2f944662167b6d1238ca37816b170ec37b','输出约定与糖果原题不同。' FROM candy
UNION ALL
SELECT '糖果题（不使用工具）','数学',E'不使用任何外部工具回答以下问题：\n\n'||prompt,'','number','21','Nanboom233/codex-candy-eval@8e7d503f45a36a737035fd6b096a0bc74e6c8085','CPA 插件使用同一变体：haowang02/cpa-plugin-codex-candy-eval@9682e76812c035e523a748620bba00c55c5970cb。' FROM candy;

INSERT INTO wayvia_quality_questions (name,kind,prompt,instructions,method,expected,source) VALUES
('数值计算','数学','计算17×19，最后一行严格写“最终答案：N”，N为整数。','','number','323','daQzi/code1024-drool-router@e49ed41b196fc9780a36ca50c8e019a6db465a0b'),
('JSON 指令遵循','格式','只返回一个JSON对象，不要解释、Markdown或额外字符：{"answer":42,"unit":"items"}','','json','{"answer":42,"unit":"items"}','daQzi/code1024-drool-router@e49ed41b196fc9780a36ca50c8e019a6db465a0b'),
('鹈鹕骑自行车（原版）','绘图','创建一个 HTML，内容是 SVG 绘制一个鹈鹕骑自行车的 2D 动画，你不需要任何测试，不要使用外部资产。','在一个 HTML 代码块中给出完整的 HTML 文件。','manual','','Nanboom233/codex-candy-eval@8e7d503f45a36a737035fd6b096a0bc74e6c8085'),
('鹈鹕骑自行车（自包含动画）','绘图','创建一个html，内容是SVG绘制一个鹈鹕骑自行车的2D动画。页面必须自包含，只使用内联SVG、CSS关键帧动画和少量JavaScript；鹈鹕、车轮、脚踏、道路和背景都要画出来，动画要可见。','只返回完整HTML源码，不要 Markdown 代码围栏，不要解释。','manual','','DR-lin-eng/sub2api-no2api@78a85e2f944662167b6d1238ca37816b170ec37b'),
('鹈鹕骑自行车（简版）','绘图','创建一个HTML，内容是SVG绘制一只鹈鹕骑自行车的2D动画','仅返回完整 HTML，使用内联 SVG 绘制动画，不引用外部资源。','manual','','daQzi/code1024-drool-router@e49ed41b196fc9780a36ca50c8e019a6db465a0b');

-- The upstream puzzle also admits box 1 (only A is true). Preserve the
-- premise, remove the ambiguity explicitly, and record the adaptation.
INSERT INTO wayvia_quality_questions (name,kind,prompt,method,expected,source,notes) VALUES
('逻辑选择题','逻辑','有3个盒子，只有一个有球。甲说球在1号，乙说球不在1号，丙说球在2号。已知甲的说法不成立，且只有一人说真话，球在哪个盒子？最后一行严格写“最终答案：X”，X只写1、2或3。',
 'text','3','daQzi/code1024-drool-router@e49ed41b196fc9780a36ca50c8e019a6db465a0b',
 '来源原题的 1 号和 3 号均满足条件。补充“甲的说法不成立”后唯一答案为 3 号。');

INSERT INTO wayvia_quality_questions (name,kind,prompt,instructions,method,source)
SELECT '鹈鹕骑自行车（多合一）','绘图',
       E'做一张精细的SVG图片，内容是鹈鹕骑着自行车在孙悟空开的大型飞机机翼上骑行，\n鹈鹕展开翅膀，上面托着秦始皇的北极熊，秦始皇骑在熊上打螺丝。鹈鹕喊出以下题目的结果数值：\n\n'||prompt,
       '不要使用工具或外部资产。在一个 SVG 代码块中给出完整的 SVG 文件。','manual', 'Nanboom233/codex-candy-eval@8e7d503f45a36a737035fd6b096a0bc74e6c8085'
FROM wayvia_quality_questions WHERE name='糖果题';

CREATE TABLE wayvia_quality_accounts (
    account_id BIGINT PRIMARY KEY,
    account_name TEXT NOT NULL,
    removed_at TIMESTAMPTZ,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    interval_minutes INTEGER NOT NULL DEFAULT 60 CHECK (interval_minutes BETWEEN 1 AND 525600),
    interval_option TEXT NOT NULL DEFAULT '60',
    question_ids BIGINT[] NOT NULL DEFAULT '{}',
    model TEXT NOT NULL DEFAULT '',
    effort TEXT NOT NULL DEFAULT '',
    version BIGINT NOT NULL DEFAULT 1,
    next_at TIMESTAMPTZ,
    pause_reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX wayvia_quality_due_idx ON wayvia_quality_accounts (next_at, account_id) WHERE enabled AND removed_at IS NULL;

CREATE TABLE wayvia_quality_workers (
    id UUID PRIMARY KEY,
    started_at TIMESTAMPTZ NOT NULL,
    heartbeat_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE wayvia_quality_batches (
    id UUID PRIMARY KEY,
    worker_id UUID NOT NULL,
    submitted_by BIGINT,
    account_id BIGINT,
    planned_at TIMESTAMPTZ,
    config_version BIGINT,
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (account_id, planned_at, config_version)
);
CREATE INDEX wayvia_quality_batches_worker_idx ON wayvia_quality_batches (worker_id, submitted_at);

CREATE TABLE wayvia_quality_runs (
    id BIGSERIAL PRIMARY KEY,
    batch_id UUID NOT NULL REFERENCES wayvia_quality_batches(id),
    account_id BIGINT NOT NULL REFERENCES wayvia_quality_accounts(account_id),
    account_name TEXT NOT NULL,
    credential_key TEXT NOT NULL,
    question_id BIGINT NOT NULL,
    question_snapshot JSONB NOT NULL,
    model TEXT NOT NULL,
    upstream_model TEXT NOT NULL,
    effort TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL CHECK (source IN ('manual','scheduled')),
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','completed','failed','cancelled')),
    verdict TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    answer TEXT NOT NULL DEFAULT '',
    output TEXT NOT NULL DEFAULT '',
    error_kind TEXT NOT NULL DEFAULT '',
    usage JSONB,
    manual_verdict TEXT NOT NULL DEFAULT '',
    manual_note TEXT NOT NULL DEFAULT '',
    manual_by BIGINT,
    manual_at TIMESTAMPTZ,
    submitted_at TIMESTAMPTZ NOT NULL,
    claimed_at TIMESTAMPTZ,
    started_at TIMESTAMPTZ,
    returned_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (batch_id, account_id, question_id)
);
CREATE UNIQUE INDEX wayvia_quality_running_credential_idx ON wayvia_quality_runs (credential_key) WHERE state='running';
CREATE INDEX wayvia_quality_history_idx ON wayvia_quality_runs (account_id, submitted_at DESC, id DESC);
CREATE INDEX wayvia_quality_queue_idx ON wayvia_quality_runs (batch_id, submitted_at, id) WHERE state IN ('queued','running');
