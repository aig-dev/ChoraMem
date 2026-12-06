# 实际接收方与原操作生命周期

2026-12-07，产品授权计划 Task 3 的中立服务切片。没有新增表、控制状态或产品数据库依赖。Core 只向既有来源 authority 传递原来源、代次、用途和 HTTP origin。

## 行为

公开 `CheckProcessingAttempt` 与来源 `CheckProcessing` 分离，防止旧服务忽略新增字段。受控尝试要求 `AttemptQualifier` 和 `memory-processing-attempt.v1`；缺方法、旧协议、未知接收方、错误 requester／用途／origin 均拒绝，不回退。专用 checker 凭据只可调用这两个只读方法；三个 SDK 仅保留认证、deadline 与原字段。独立未登记模式继续由持久 CoreStore 判断。

参考 Worker 的默认官方 SDK 在实际 HTTP 前检查，保持原 scope／RPC 生命周期，取消／关闭的延迟检查不能发送，嵌套操作不可换入新准入。禁止重定向／SDK 重试，保留被 SDK 包装的拒绝类型；自定义 TextModel 仍须履行每次实际外发校验的契约。

## 已执行验证

日志位于 `/private/tmp/controlled-memory-20261206`：

- `product-core-attempt-red.log` 四项缺口失败；对应服务与 HTTP 回归 green。专用凭据初次调用新方法在 `product-core-attempt-auth-red.log` 拒绝，加入唯一新增只读方法后通过。
- `product-core-attempt-go-regression.log` 唯一失败是冻结 RPC 签名清单尚未增加新方法；同步明确协议清单后，`product-core-attempt-transport-green.log` 的八个受影响 Go 包 race 通过。新增测试使用真实本机 gRPC／Connect 和 HTTP authority，覆盖旧协议、接收方拒绝、重授后旧快照及请求身份。
- `product-worker-http-red.log` 八项失败复现实际 SDK 未检查接收方、丢失／关闭 scope 仍发送、来源接口误充实际发送许可、嵌套替换和默认重定向。修复后定向 32 项通过；补充 RPC deadline／取消及等待中 scope 关闭后，`product-worker-http-regression.log` 全量 **240 passed／11 skipped**，11 项为既有付费语义 opt-in 测试。
- `product-receiver-cross-process.log/json`：实际新版 memoryd、参考 Worker、生产 MemoryIndex 在 PostgreSQL／MySQL 两种 Core 存储下均通过启动健康 200、正向来源→Worker→结果→检索、接收方拒绝零模型／embedding、旧来源 authority 协议拒绝、另一来源控制者撤回、三进程重启、旧请求不能复活、新代操作成功和迟到 embedding 不发布。每个数据库正向阶段模型 5 次、embedding 13 次；所有内容和接收方均为本机合成夹具。authority 是协议计数器，产品 Gate 的真实 PostgreSQL 检查在 Chorai 仓库单独验收。临时数据库及子进程已清理。

补充解析反例 `product-core-authority-json-red.log` 复现两种协议各四项大小写／重复字段被接受；响应现在仅接受唯一、精确的 `protocol`／`allowed`，来源和实际尝试共用严格解析。严格解析修复后的 `product-core-authority-json-green.log` 四包 race 通过；重新构建后二次实际双数据库联调通过（`product-receiver-cross-process-final.log/json`）：PostgreSQL 观察到模型 5 次／embedding 14 次，MySQL 为 5／13，拒绝与持久结果断言均保持。最终测试二进制 SHA-256 为 `452428868610e2995e16c4eca847505601076f0f6eb1f27908c0baff06905d9a`。

`product-core-attempt-release-final.log` 的当前代码独立干净导出 `make release-gate` 完整通过：Go test／race／vet／build、proto lint／drift、双数据库及传输、三个 SDK 生成／测试／打包、Worker 240 项通过／11 项既有付费测试跳过、Go→Python smoke、Compose 和离线 eval。较早的 `product-core-attempt-release.log` 也通过，但其导出在严格解析补丁之前，不作为最终代码的证明。保留既有 Python 异步夹具和 Node 工具提示。上述组件证据不代表调用方完整账号授权、公开 UI、全部持久 owner 和上线交付已完成。
