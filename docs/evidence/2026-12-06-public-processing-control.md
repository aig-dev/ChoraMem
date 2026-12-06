# Core 公共控制与只读资格检查

日期：2026-12-06。对应 Chorai 受控 Memory 执行计划 Task 2；当前协议见 [公共处理控制](../processing-control.zh-CN.md)。本阶段没有开启产品统一授权入口，也没有完成受控 Memory 正向执行。

## 改动

独立 ChoraMem 增加 Set/GetProcessingControl、CheckProcessing 和 Go／Python／TypeScript 薄 SDK。Set/Get 必须由同 controller 的认证租户调用；单独的服务检查凭据只能 Check，不能读控制详情、修改控制或保存事实。

控制写入分为 Stage、无数据库事务的 Index 屏障 RPC、精确 Confirm。较新状态不能被迟到确认覆盖，失败保持 pending。两种关系库使用同一合同；Check 在同一语句快照检查 requester 及全部来源控制者，然后调用产品来源 authority，再重查当前代次。任何缺失、未确认、撤回、陈旧或不可达情况拒绝。HTTP authority 只接收身份元数据，不接收正文；无重定向／肯定结果缓存，严格验证有界响应。

独立 memoryd 已接线固定 authority URL／token／超时、只读检查 token 和公共服务；Compose 可传递这些可选设置。开启缺少 authority 时保持 pending；关闭不要求 authority 在线。旧未登记独立调用保留；已登记租户的旧处理入口仍关闭。

## 验证证据

私有输出位于 `/private/tmp/controlled-memory-20261206/`，凭据均为本次任务随机生成，未访问用户账号或实际模型服务。

- RED：存储缺少精确确认／检查、服务与认证方法缺失、公共传输尚未接线、HTTP authority 缺失、三个 SDK 方法缺失，分别保留日志。
- 两个真实数据库上的 gRPC／Connect 合同通过：本人／他人／缺失认证、只读凭据限制、pending、全部来源当前代次、authority 拒绝、撤回／重授、乱序／丢回执重试、网络回调中修改控制且不持数据库锁。
- 完整 `go test -race -count=1 ./...` 覆盖两种实际数据库；存储包和其他执行包通过。首次仅两个冻结公共 RPC 清单测试因本次增加三个接口失败；更新设计已明确新增的签名后，`internal/contract` 与 `cmd/memoryd` 单独 race 重跑通过。未把首轮末尾 FAIL 改写成全绿；完整组合 release-gate 仍在计划末尾执行。
- `make proto-lint proto-check`、`go vet ./...`、`make verify-deployment` 通过。
- `make verify-sdks` 通过：Go SDK、Python 46 项、TypeScript 40 项、生成漂移和独立发布包。保留已有 pytest-asyncio 提示。
- 编译实际 memoryd，分别使用 PostgreSQL／MySQL 启动并重启，启动前后 `/health/ready` 均为 200；实际 HS256 JWT／检查 token 验证 Set/Get/Check、来源 authority 撤回、旧请求重试、重授只允许新快照和关闭时普通来源保存。`public-control-smoke.json` 记录二进制 SHA-256 与结果。两次数据库／进程已清理；任务共享数据库容器保留供后续合同。

## 剩余边界

这里的 applied 仅确认本批已实现的 Core／Index 控制屏障，不能据此宣称完整 Worker 在途多步外发已停止。持久来源初次接纳、任务代次与完整依赖闭包、Worker 每次外部尝试、Index 到 Core 的资格回查和 Chorai CONTROL 消费者仍待接线。Chorai 固定 SDK 未升级、账号统一授权 API／两端设置未开启，CONTROL 继续 pending。后续继续全部业务出口、30 天注销恢复与最终固定版本验收；不以此阶段替代首发目标。
