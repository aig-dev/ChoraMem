# 持久来源与受控 Memory 生命周期

日期：2026-12-06。受控执行计划 Task 3 的限定结果；产品统一授权入口仍未开放，尚未完成实际 Worker／Index／Chorai 的完整跨进程流程。

## 行为与数据归属

- SourceEvent／Outcome 的 provenance 为可信 Harness 提供的不可变来源闭包；processing 保存首次接纳代次。普通事实可以保存，未获接纳的旧来源不能事后补许可。
- 现有 consolidation_jobs 冻结全部实际输入依赖，覆盖模型没有列入 BASIS 的辅助记忆与来源。旧任务遇到撤回或重新授权终止，后续合格任务继续；重试不刷新代次。
- 结果版本保存全部实际来源；新任务可按当前许可复用已完成结果，不能展开已失效的旧原文。Context 冻结完整操作快照；投影队列保持原代次，独立结果重建可重新核验，DELETE 继续。
- 全部控制者稳定排序先锁，外部调用释放事务，返回后重构请求并验证后提交。迁移 006 只扩展现有表，仍为 20 张活动表。
- 四个新 qualified lifecycle RPC 和三个薄 SDK 阻止旧服务静默忽略元数据。旧 Worker 对受控输入关闭；示例 OpenAI Agents／Vercel AI Harness 拒绝受控冻结 Context，避免在没有逐次检查时外发。

## 验证

私有证据目录 `/private/tmp/controlled-memory-20261206/`；只使用本任务随机凭据、专用数据库和计数回调，没有实际模型服务或用户账号。

- 来源、队列、全部输入闭包、重授复用、投影与选择均保留 RED／GREEN。两种真实数据库验证控制者混合来源、撤回竞争、无事务网络回调、旧任务退役及后续队列推进。
- `processing-task3-race.log`：完整 `go test -race -count=1 ./...` 全部通过，PostgreSQL 52.788 秒、MySQL 97.272 秒；`go vet ./...`、proto lint／生成漂移通过。
- `processing-task3-sdks-final.log`：干净 SDK 发布检查通过，Go SDK、Python 48 项、TypeScript 42 项，包含类型检查、生成一致性和发布包。已有 pytest-asyncio 提示保留。
- 实际 gRPC／Connect 新生命周期在两库通过；专用只读 token 对四个写入／选择接口均拒绝。空响应和不支持新方法无旧路径回退。
- 编译 memoryd，在两个新数据库分别启动与重启，`/health/ready` 都为 200；JWT／检查凭据、qualified 来源／Select／Delivery／AgentAct／Outcome、冻结快照与重启后重放均通过。`public-lifecycle-smoke.json` 保存二进制 SHA-256 和结果；测试数据库／进程已清理。

首次广泛回归发现旧队列冻结与新 intake 的竞争缺少插入冲突后重读，已恢复并在双库原用例及完整回归通过。真实启动脚本首次把 Outcome ID 当成 source_ref；按既有合同改为非空、Episode 和精确回执重放校验后通过，原失败日志保留。两者没有被隐藏或算成首轮全绿。

## 未完成范围

下一阶段是实际 Worker 新协议与每次模型 lane／retry 检查，随后接通 Index 的 Core 回查、Chorai CONTROL 消费和固定版本全进程验收。薄 SDK 不是完整受控 Harness；调用方仍拥有来源归属、prompt 输入和 Provider 重试资格。之后继续全部产品出口、统一授权界面、30 天注销恢复与固定候选版本核心流程；本阶段不等于上线 ready。
