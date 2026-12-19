# 公共处理控制

2026-12-06：公共控制、可信来源初次接纳、持久 Job 快照、Core 选择／写入与投影资格、Worker 与外部 Index 逐次回查已通过实际多进程允许／撤回／重启／重授验收。Core 两种数据库及独立干净导出发布门通过；部署必须固定兼容的 Core、Worker 和 Index。产品账号授权、来源资格服务和受控 Harness 仍由调用方完成。[验收范围](evidence/2026-12-06-controlled-memory-integration.md)

## 公开接口与权威

`memory.v1.MemoryCore` 同时通过原生 gRPC 和 HTTP/Connect 提供：

| 方法 | 身份要求 | 返回含义 |
| --- | --- | --- |
| SetProcessingControl | 认证租户等于 `control.controller_ref` | 实际控制状态；可能已被较新意图替代 |
| GetProcessingControl | 认证租户等于 `controller_ref` | 当前意图及确认代次；无 state 表示从未登记 |
| CheckProcessing | 同租户身份，或专用只读检查凭据 | 来源资格检查；不确认外部模型接收方 |
| CheckProcessingAttempt | 同上 | 当前原快照和实际模型 origin 同时允许；不产生可缓存许可 |

控制状态包含 `control{controller_ref,generation,enabled}` 与 `applied_generation`。客户端只在返回的控制者、代次、enabled 和 applied_generation 都与自己的意图匹配时确认该命令。较新状态是实际状态，不是旧意图已应用。Get 无 state 不能当作用户同意。

Set 的步骤依次为：持久化 Stage → 释放事务 → Index ApplyProcessingControl → 精确 Confirm。Index 不配置时省略远程屏障；配置但不支持控制 RPC、响应冲突或调用失败时不确认。Stage 立即阻止新的旧上下文处理；只有 Index 返回完全匹配的意图才能确认其屏障。确认写入失败不返回成功，响应丢失可重读并按相同代次重试。较新意图不会被迟到确认覆盖。

Check 先用一次数据库语句核对所有 grants，要求 enabled、generation 精确匹配且 applied_generation 已追上；然后在无事务状态下访问来源 authority，最后重新核对所有 grants。缺失、未确认、撤回或陈旧代次拒绝；一个来源控制者撤回也阻止其他 requester 使用它。重新授权不会刷新旧请求。快照规范化与 64 KiB 身份字节预算在公共 `processing` 包和公共 protobuf 中定义，来源 anchors 与代次不是内容读取许可。

五个 purpose 取值为 `memory.source.admit`、`memory.index.search`、`memory.index.upsert`、`memory.consolidation`、`memory.select`。未知值拒绝。独立且从未登记的调用者可以省略 processing；登记后不能通过省略快照退回旧模式。

实际外发调用独立的 `CheckProcessingAttempt`，仅接受三个模型用途（index search、index upsert、consolidation）和从最终 HTTP 请求提取的规范 `origin`。origin 只含 HTTP(S) scheme、host 和非默认 port，不含凭据、路径、查询或 fragment；接收方是否合格由来源 authority 决定。独立 Core 不内置某个产品的公网／私网策略。新 RPC 不回退旧方法；旧服务不能通过忽略可选字段而误放行。未登记独立模式仍由 CoreStore 判断，已登记租户缺快照拒绝。

## 来源 authority

Core 不持有产品的内容权限数据库。操作方配置固定 HTTP(S) URL、独立 Bearer token 和超时（默认 5 秒）。Core 对该 URL POST，仅发送权限元数据，不发送待处理正文：

```json
{
  "protocol": "memory-processing-authority.v1",
  "purpose": "memory.index.search",
  "processing": {
    "requester_ref": "requester",
    "grants": [
      {"controller_ref": "requester", "generation": "7"},
      {"controller_ref": "source-owner", "generation": "3"}
    ],
    "sources": [{"controller_ref": "source-owner", "source_ref": "source:item"}]
  }
}
```

`processing` 使用规范 protobuf JSON（uint64 是十进制字符串）。authority 必须从自己的真源验证 requester 当前能否使用每个真实来源、声明控制者是否匹配，以及产品侧资格。不能仅因为请求声明了 grants/sources 就放行。

成功响应必须是 HTTP 200 和完整 JSON：

```json
{"protocol":"memory-processing-authority.v1","allowed":true}
```

`allowed:false` 或 HTTP 403 表示拒绝。缺字段、协议不符、未知／大小写变体／重复字段、尾随 JSON、超过 4 KiB、网络失败、其他状态或超时都按不可用拒绝。Core 不跟随重定向，不做应用层重试，不缓存允许结果，不把响应正文或凭据写入错误。资格查询不能为后续模型重试提供可复用通行证。

`CheckProcessingAttempt` 使用同一配置 URL／凭据，但请求协议固定为 `memory-processing-attempt.v1`，在相同元数据外增加 `origin`（例如 `https://model.example`）。响应也必须使用这一新协议。受控尝试需要实现 `AttemptQualifier`；只有旧来源资格接口或返回旧协议的 authority 一律不可用。来源检查继续使用原三字段协议，实际发送不能借用它的成功。两种检查都在远程调用前后核对持久控制代次，不跨网络持有数据库锁。

## 运行配置

- `MEMORYD_PROCESSING_AUTHORITY_URL` 与 `MEMORYD_PROCESSING_AUTHORITY_TOKEN` 同时配置；缺失时开启意图保持 pending。关闭意图不要求 authority 可用。
- `MEMORYD_PROCESSING_AUTHORITY_TIMEOUT` 为正时间间隔，默认 5 秒。
- `MEMORYD_PROCESSING_CHECKER_TOKEN` 为至少 32 字节、无空白／控制字符的独立随机凭据。只准调用 `/memory.v1.MemoryCore/CheckProcessing` 和 `/memory.v1.MemoryCore/CheckProcessingAttempt`，不可 Set、Get、Select 或保存事实；其他方法均拒绝。Worker 和 Index 可用 Connect JSON 调用，无需持有用户写权限。
- 不向浏览器或 iOS 分发服务凭据。常规 Set/Get 继续使用现有租户 JWT。
- `trusted_loopback` 仍是受信任本机开发模式；专用 token 的限制不把该模式变成面向不可信本机进程的隔离边界。部署采用 JWT。

同代重试可收敛部分失败。配置变化、重启不能删除 processing_controls 来恢复旧模式；Index Reset 也保留控制记录。普通事实保存与 DELETE 清理保持可用。Go、Python、TypeScript SDK 仅映射字段、认证与 deadline，不复制控制状态机。

## 来源、任务与复用

`SourceEvent.provenance` 是由可信 Harness 提供的全部来源控制者／物理来源闭包；`processing` 是首次接纳时的不可变快照。Outcome 使用相同字段。Core 不从 actor、tenant 或文本推断所有者，也不把来源声明当读取许可。新接纳在事务外核对来源 authority，随后稳定排序锁定全部控制者、重查当前代次，再保存原始来源。精确重放只恢复原事实；第一次没有 admission 的历史来源不能补上新代次。

新客户端的四个 lifecycle 方法一律调用 `ObserveSourceEventQualified`、`SelectMemoryQualified`、`RecordMemoryDeliveryQualified`、`ReportOutcomeQualified`。它们使用显式 request／receipt 或 context envelope，旧服务会拒绝未知方法，客户端不回退。旧 Select 拒绝已登记调用者；旧 intake 不接受 processing，普通第一方保存仍可用。

既有 `consolidation_jobs` 和 `memory_index_operations` 保存操作快照；失效 Job 终止并让后续合格工作推进。Worker 输入的所有实际依赖，包括没有出现在模型 BASIS 中的旧记忆、提示与辅助来源，都必须加入 Job，重试只能加入新依赖，不能刷新或删去已见代次。最终提交按全部控制者 → Job／run／owner 顺序锁定并重建输入，网络调用不持事务。

完成的 Recollection／Seed 版本保存不可变来源闭包。新任务可依据当前来源权限重新取得代次并复用完成结果；旧 raw Episode 仍须原始 admission，不能借结果展开旧正文。已排队投影保留原代次，独立结果重建使用当前许可，旧 raw 投影不复活，DELETE 始终可清理。

### 新选择中的可选来源

一次新选择的当前 Situation 始终必需。如果只有部分历史来源被明确拒绝，不能把它们送入模型，也不能让它们永久阻止不相关的新请求。正常路径仍只核对一次完整集合。仅在明确拒绝、原控制者代次仍有效且当前 Situation 独立通过时，事务外核对每个候选版本及所用锚点组成的整体，以及每份 EpisodeEvidence。只移除明确被拒绝的整项，不从一个结果的来源中摘掉单个依赖。对剩余材料重新选择，必须通过完整资格检查、锁内重建与原有 hash 核对。服务不可用、代次变化、无法定位拒绝项或最终拒绝均停止，不写 Context。精确历史回放、控制和 Worker 协议保持原行为。

巩固时当前窗口和已冻结的历史依赖始终必需。只有尚未消费的历史候选可在首次对外发送前排除。明确拒绝时按原始 Episode、Outcome、已有记忆版本的完整来源重查，重新组装一次，并在锁内按同样范围核对。不得为旧 Job 换授权或删掉已消费的来源。Worker 返回后任一来源失效仍拒绝整次写入。双数据库合同覆盖同一所有者下部分拒绝、当前请求拒绝及 authority 故障。

Select 冻结并返回完整 `MemoryContext.processing`。排名时不合格的 raw anchor 只保留因果身份，不参与文字／索引匹配或 EpisodeEvidence；结果来源仍需当前资格。精确 Select／Replay 读取已冻结 Context，不刷新代次、不调用外部服务；它不是再次向模型外发的许可证。

迁移 006 只向现有来源、Job、版本、投影操作和 Context 表增加 JSON 元数据，活动表仍为 20 张。Go／Python／TypeScript 薄 SDK 保留原调用方法名并使用 qualified RPC。示例 OpenAI Agents／Vercel AI Harness 尚无逐次 Provider 检查，明确拒绝带 processing 的 Context；需要受控 Harness 的调用方应使用薄 SDK 并在实际外发边界检查。

## 当前剩余工作

Core 正向存储与公共生命周期合同已通过双数据库测试。Worker 保留 trusted tenant／原快照：每个模型 lane 读来源资格，生产默认 SDK 的实际 HTTP hook 使用 `CheckProcessingAttempt`。scope 不可嵌套替换，复制 scope 随原 RPC 关闭；取消／deadline 在资格等待前后重查。SDK 包装的权限异常保留原类型，重定向与重试关闭，旧 Worker 方法拒绝。示例 Harness 仍不支持受控 Context。Worker 配置与限定证据见 [参考 Worker](../worker/python/README.md) 和 [逐次资格验收](evidence/2026-12-06-qualified-worker.md)。

外部 Index 到 Core 的检查及调用方 CONTROL 消费已在合成隔离环境接通，两个 Core 数据库均通过实际多进程验收。此结果不代表某个产品的账号授权／界面、来源真源校验及全部模型出口已接通；未登记模式不能替代产品用户的明确同意。前阶段证据保留：[来源与任务](evidence/2026-12-06-qualified-memory-lifecycle.md)。


2026-12-07 实际接收方补验：新版 Core／参考 Worker／外部 Index 在独立 PostgreSQL 和 MySQL 下完成实际进程启动、健康检查、正向形成／检索、接收方拒绝时零模型／embedding、旧来源协议不能替代新决策、跨来源撤回、三进程重启、旧任务拒绝及重授新操作。合成 authority 只验证中立协议；产品真源与账号流程属于调用方。见[接收方验收](evidence/2026-12-07-processing-attempt.md)。
