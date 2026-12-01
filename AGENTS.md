# AGENTS.md

## Wayvia 版本号约定

- 本仓库 Wayvia 定制版的版本号来源为 `backend/cmd/server/VERSION`；修改版本前先读取该文件。
- 版本格式固定为 `<上游版本号>-wayvia`，不带前导 `v`。例如，上游 `v0.2.22` 对应 `0.2.22-wayvia`。
- 不追加 `.0.1`、修订序号、日期或其他后缀。当前上游版本内的定制修复不自行改变版本号；除非用户明确要求调整规则。
- 合并新的上游版本后，仅同步上游版本号并保留 `-wayvia` 后缀，不直接使用上游原版版本号。
- 构建参数或发布说明中的应用版本须与上述文件一致；历史发布记录中的原始版本不追溯改写。

## 合并上游时保留 Codex 定时巡查兼容

Wayvia 修复 `a7cebecae` 解决了已有工具调用历史的会话再次触发定时巡查时出现的 `Tool output has no call_id` 错误。合并上游时，HTTP 和 WebSocket 两个入口都要保留以下行为：

- 在校验工具结果的 `call_id` 前，将 `codex_app` 命名空间下 `automation_update` 注入的无 `call_id` 完整心跳识别为用户消息。完整心跳包含 `automation_id`、`current_time_iso` 和 `instructions`。请求带有 `previous_response_id` 时也要支持。
- 保留原有工具调用、结果、顺序及 `previous_response_id`。普通工具结果仍按原协议校验 `call_id`。

合并后在 `backend` 目录运行 `go test -v ./internal/handler -run '^(TestScheduledHeartbeatWithToolHistory|TestNormalizeCodexAutomationBootstrap.*)$' -count=1`，确认 `TestScheduledHeartbeatWithToolHistory` 实际运行并通过。

## 合并上游时保留账号降智检测

- 合并前按[账号降智检测实施与上游合并说明](docs/账号降智检测实施与上游合并说明.md)核对功能源码已纳入合并基线。解决冲突时保留管理员路由与审计、服务注入、检测队列启停、菜单、页面和结果原因字段。
- 保留线上已执行的 `backend/migrations/253_wayvia_account_quality.sql` 原文件名和内容。合并后按说明验证迁移、队列心跳、手动与定时检测及结果展示。
