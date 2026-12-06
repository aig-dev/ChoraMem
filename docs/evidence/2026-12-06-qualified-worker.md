# Worker 逐次处理资格

日期：2026-12-06。受控执行计划 Task 4；本阶段完成 Worker 新协议和每次实际尝试的检查，不代替完整产品授权和全进程组合验收。

## 实施

Core 一律调用 `ProcessConsolidationWindowQualified`，携带可信租户、冻结 processing 和原文本 request；不回退旧方法。Worker 旧 RPC 明确拒绝。元数据不进入模型提示或遥测。

每个 lane 和实际 Responses 请求前都只读回查 Core；无允许缓存，HTTP 无重定向／重试，响应严格限长。空快照也回查，执行中首次登记会阻止后续 lane。授权拒绝与不可用保持独立失败，不能被当成模型错误触发 fallback。取消不再调用模型，RPC 退出后继承上下文的子任务失效；checker 不能改写后续尝试的原快照。

SDK 与注入 client 均指定 `max_retries=0`；失败由原持久 Job 重试并重新核验。自定义 TextModel 的 complete 只准一次外部尝试。运行配置使用 Core 的专用只读 token，Compose 明确连接自己的 Core，不给 Worker 用户写权限。

## 验证

私有日志位于 `/private/tmp/controlled-memory-20261206/`，未调用真实付费模型。

- 先复现 Go 旧 RPC 丢失快照和真实 OpenAI SDK 隐式二次 HTTP；修复后新 RPC 保留精确来源，错误不回退，SDK 本地 HTTP 计数为一次。
- `worker-release-final.log`：干净 Worker 环境 228 项通过、11 项明确跳过（需真实模型的 opt-in 语义测试）；生成漂移、独立 wheel、实际 Go→Python 正常／受控请求、陈旧请求拒绝和旧 RPC 拒绝通过。
- 定向测试覆盖撤回／首次登记后的下一 lane 与同任务重试拒绝、authority 不可达、取消、并发隔离、子任务结束、快照别名和 Provider 请求前再次撤回。
- Go Worker／冻结协议／memoryd 的 race 回归、`go vet ./...`、proto lint／drift 与 Compose 接线门禁通过。
- 原语义回归改用显式测试 checker 和新 RPC；真实运行时没有允许开关。独立 opt-in 诊断只接受其固定测试租户的无快照输入，拒绝受控输入；只做编译检查，没有运行付费诊断。

## 剩余

Index 的 Core 回查、Chorai CONTROL 消费与固定版本完整多进程允许／撤回／重启／重授流程在 Task 5。产品统一授权接口／两端入口、全部 AI 出口与 30 天注销恢复继续属于父目标；发布部署由用户负责。本阶段不关闭上线 P0。
