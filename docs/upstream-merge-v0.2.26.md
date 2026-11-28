# v0.2.26 本地合并记录

2026-11-28，`main-wayvia` 从 `cc8bc4fde` 合并正式标签 `v0.2.26`（`9494105c7`），共同祖先为 `v0.2.25`。标签内 `VERSION` 仍为 `0.2.25`，Wayvia 按正式标签设置为 `0.2.26-wayvia`。

## 合并取舍

- Codex 请求上下文同时识别 Wayvia 的 `browser_tabs` 和上游的 `terminal_info`，按不可信用户文本处理。
- 账号创建成功后刷新列表和代理数量；编辑账号后保留余额更新回调，账号健康入口继续保留。
- 从合并后的依赖定义重新生成 Wire。OpenAI 配额服务保留 `accountTestService`，账号用量服务接入 `opsService`。
- 在更新合并说明前，逐文件对比确认：187 个仅上游修改的文件与标签一致，215 个仅 Wayvia 修改的文件与合并前一致。14 个交叉文件中，除版本号和重新生成的 Wire 外，12 个均保留双方补丁的增删行及顺序。

## 本地验证与发布边界

- 在隔离 PostgreSQL 上验证固定 IPv6 OAuth 账号编辑及凭据保护、导入新 token 时更新原账号、暂停账号恢复时保持原绑定和暂停状态，并运行余额和健康策略相关回归。
- 前端类型检查、账号创建/编辑/列表/用量/导入等 7 个文件的 258 项测试通过。协议转换包通过；Codex 上下文、图片输入声明、Kimi 及渠道展示实际响应模型的定向回归通过。前端构建和嵌入前端的后端构建成功，本地二进制报告 `0.2.26-wayvia`。
- 本次无 SQL 迁移。定价资源 `backend/resources/model-pricing/model_prices_and_context_window.json` 已与上游标签逐字节核对。**若发布时继承旧镜像，只复制二进制不够**：还须将该文件复制到 `/app/resources/model-pricing/`，并在最终镜像中核验其摘要；仓库标准 Dockerfile 已复制资源目录。
- 上游的行为变化包含 Chat 转 Responses 的长度截断以 `response.incomplete` 收尾、Anthropic 中断流计入已报告的输出 token、Antigravity 配额全池耗尽时改返 503/502，以及 Kimi K3.1 Pro 的参考计费变化。以上记录属于本地合并验证，不代表生产切换或真实模型调用验收。
