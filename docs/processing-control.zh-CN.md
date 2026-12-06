# 公共处理控制

2026-12-06：控制接口、精确确认与独立资格检查已实现；可信来源接纳、队列快照与 Worker 逐次检查仍在实施。此阶段登记一个控制者会关闭其旧处理入口，不能用于宣称受控正向流程已经可用。完整产品链路须使用兼容的 Core、Worker 和 Index 固定版本。

## 公开接口与权威

`memory.v1.MemoryCore` 同时通过原生 gRPC 和 HTTP/Connect 提供：

| 方法 | 身份要求 | 返回含义 |
| --- | --- | --- |
| SetProcessingControl | 认证租户等于 `control.controller_ref` | 实际控制状态；可能已被较新意图替代 |
| GetProcessingControl | 认证租户等于 `controller_ref` | 当前意图及确认代次；无 state 表示从未登记 |
| CheckProcessing | 同租户身份，或专用只读检查凭据 | 空响应表示检查当时允许；失败不暴露其他控制者状态 |

控制状态包含 `control{controller_ref,generation,enabled}` 与 `applied_generation`。客户端只在返回的控制者、代次、enabled 和 applied_generation 都与自己的意图匹配时确认该命令。较新状态是实际状态，不是旧意图已应用。Get 无 state 不能当作用户同意。

Set 的步骤依次为：持久化 Stage → 释放事务 → Index ApplyProcessingControl → 精确 Confirm。Index 不配置时省略远程屏障；配置但不支持控制 RPC、响应冲突或调用失败时不确认。Stage 立即阻止新的旧上下文处理；只有 Index 返回完全匹配的意图才能确认其屏障。确认写入失败不返回成功，响应丢失可重读并按相同代次重试。较新意图不会被迟到确认覆盖。

Check 先用一次数据库语句核对所有 grants，要求 enabled、generation 精确匹配且 applied_generation 已追上；然后在无事务状态下访问来源 authority，最后重新核对所有 grants。缺失、未确认、撤回或陈旧代次拒绝；一个来源控制者撤回也阻止其他 requester 使用它。重新授权不会刷新旧请求。快照规范化与 64 KiB 身份字节预算在公共 `processing` 包和公共 protobuf 中定义，来源 anchors 与代次不是内容读取许可。

四个 purpose 取值为 `memory.index.search`、`memory.index.upsert`、`memory.consolidation`、`memory.select`。未知值拒绝。独立且从未登记的调用者可以省略 processing；登记后不能通过省略快照退回旧模式。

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

`allowed:false` 或 HTTP 403 表示拒绝。缺字段、协议不符、未知字段、尾随 JSON、超过 4 KiB、网络失败、其他状态或超时都按不可用拒绝。Core 不跟随重定向，不做应用层重试，不缓存允许结果，不把响应正文或凭据写入错误。资格查询不能为后续模型重试提供可复用通行证。

## 运行配置

- `MEMORYD_PROCESSING_AUTHORITY_URL` 与 `MEMORYD_PROCESSING_AUTHORITY_TOKEN` 同时配置；缺失时开启意图保持 pending。关闭意图不要求 authority 可用。
- `MEMORYD_PROCESSING_AUTHORITY_TIMEOUT` 为正时间间隔，默认 5 秒。
- `MEMORYD_PROCESSING_CHECKER_TOKEN` 为至少 32 字节、无空白／控制字符的独立随机凭据。只准调用 `/memory.v1.MemoryCore/CheckProcessing`，不可 Set、Get、Select 或保存事实；其他方法均拒绝。Worker 和 Index 可用 Connect JSON 调用，无需持有用户写权限。
- 不向浏览器或 iOS 分发服务凭据。常规 Set/Get 继续使用现有租户 JWT。
- `trusted_loopback` 仍是受信任本机开发模式；专用 token 的限制不把该模式变成面向不可信本机进程的隔离边界。部署采用 JWT。

同代重试可收敛部分失败。配置变化、重启不能删除 processing_controls 来恢复旧模式；Index Reset 也保留控制记录。普通事实保存与 DELETE 清理保持可用。Go、Python、TypeScript SDK 仅映射字段、认证与 deadline，不复制控制状态机。

## 当前剩余工作

本接口尚未开放已登记租户的正向 Select/Consolidate 路径。后续需把可信来源的初次接纳与每次操作的代次快照持久化到现有来源、Job 和结果上，增加 Worker 每次真实外部尝试的资格回查，并接线 Index 的 Core 回查。旧无上下文 Job 不因重新授权复活；完成结果的复用必须重新校验其真实来源。完整验收包括独立进程中的允许、撤回、重启、旧任务拒绝和新授权工作，不以控制接口的单独成功替代。
