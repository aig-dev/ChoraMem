# 受控 Memory 组合验收

2026-12-06，Core 代码固定 a4ccfe27e361061b2015168134f8804a50d08004。实际 memoryd、参考 Python Worker 与外部 PostgreSQL MemoryIndex 独立进程，在 PostgreSQL／MySQL 两种 Core 数据库上完成：

- 控制登记并精确确认；带来源资格的新输入经过模型、规范版本、投影与检索。
- A 来源被 B 使用，在实际模型 HTTP 被阻塞时撤回 A；确认后无下一次模型请求、无迟到规范结果。
- 三个进程重启后，Core／Worker／Index 仍拒绝旧快照与重试。
- 重新授权仅允许新工作；已完成记忆通过当前来源许可复用，撤回前未完成的 raw 工作不复活。
- 独立阻塞真实 embedding HTTP，确认撤回后释放，向量事务拒绝迟到写入。

测试端点仅使用合成数据和回环 HTTP，来源服务为有限测试夹具，不表示产品权属服务已验证。模型／embedding 不使用付费服务。逐轮数据库及进程已清理。

`make release-gate` 在无父目录依赖的干净导出通过：完整 Go test／race／vet、PostgreSQL／MySQL 集成、proto lint／漂移、独立构建、三套 SDK（Python 48、TypeScript 42）、Worker（228 pass，11 个 live-model 显式跳过）、Compose、离线评测（Python 571 pass／2 个可选缓存跳过，TypeScript 3 pass）。

本机证据在 /private/tmp/controlled-memory-20261206/core-full-release.log 与 cross-process-final.json；后者保留二进制及程序 SHA-256。PostgreSQL／MySQL 两轮模型调用均为 5，embedding 分别 14／13，来源检查 69／68；不是性能基准。

首轮测试曾误为无内容 Context 提交空 delivery，被现有合同正确拒绝；夹具已修正，不改变生产语义。示例 OpenAI Agents／Vercel Harness 仍拒绝受控 Context。发布调用方必须提供真实来源权限服务和逐次模型检查，不能把精确历史重放、未登记模式或本次合成允许响应当作用户同意。
