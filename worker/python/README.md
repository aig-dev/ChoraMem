# Memory Core 参考推理 Worker

这是 `memory.inference.v1.InferenceWorker` 的独立 Python 参考实现。每个
`ProcessConsolidationWindowQualified` 是一个无状态 RPC。旧无资格方法明确拒绝。普通窗口只调用一次统一 tagged-text
模型；具有完整跨 session 因果配对的窗口可增加一次 focused Disposition formation，缺失的
feedback 和 Recollection 各可增加一次后备，因此调用上限为四次，全部发生在后台。

除精确 `NO_CHANGE` 的确定性归一、同一 BASIS 中合法引用的精确去重、focused 正文绑定和
字节护栏外，Worker 不取得写入权威。连续且全为已提供引用的依据列表中，重复 `BASIS` 分隔
标签也可机械合并；Core 仍负责最终语法、资格和原子提交。

若首个非空白行恰为 Core 已提供的 `NEW_RECOLLECTION` 或 `NEW_DISPOSITION`，且下一非空白行
恰为 `APPLICATION`，Worker 会机械补回遗漏的首行 `TARGET`。该兼容只处理新对象的首个块，
不补既有 Target、后续缺失标签或其他语法，也不改正文和引用；补全后仍受 64 KiB 输出上限约束。

Worker 是无状态文本处理器：

- 不连接数据库，也没有 Memory 写权限；
- 不创建 scope、identity、job ref、Seed ref 或 Episode ref；
- `job_ref` 仅供 Core 关联任务，不会进入模型上下文；
- 模型只能逐字选用 Core 给出的 `allowed_target_refs` 和 `allowed_basis_refs`；
- 不要求模型输出 JSON、confidence、分数或权重；
- 模型后端只能返回完整文本；截断或未完成响应必须抛错，沿既有 Job 重试路径处理，不能冒充空文本 no-op；
- 输出格式错误或引用越界时，由 Core 将结果安全地视为 no-op。

协议中的真实服务名是 `InferenceWorker`，RPC 为
`ProcessConsolidationWindowQualified`。模型返回零个或多个以下文本块；没有可靠变化时可返回单 token
`NO_CHANGE`，参考 Worker 会将它确定性归一为空文本再交给 Core：

```text
TARGET
NEW_RECOLLECTION
APPLICATION
OTHER
CHANGE
TEXT
用户对花生严重过敏，未来推荐食物时需要避开花生
BASIS
episode-01
episode-02
```

每个块固定为 `TARGET / APPLICATION / CHANGE / BASIS`。`TARGET` 只能是
`NEW_RECOLLECTION`、`NEW_DISPOSITION` 或 Core 明确允许的既有稳定版本引用；
`APPLICATION` 只能是 `SELF`、`OTHER`、`RELATION` 或 `SITUATION`；`CHANGE` 只能是
`TEXT`、`ADAPT`（两者下一行均为一行长期记忆文本）、`KEEP`、`REENACT` 或 `INHIBIT`。Core 也兼容旧的
`TEXT <one-line text>` 写法。新对象的稳定引用始终由 Core 分配，
而不是由模型生成。Worker 只复制 Core 给出的 refs；具体对象种类、operation、scope
与 Basis 的资格由 Core 校验。

提示词只解释 Core 已冻结的资格标记：既有 Recollection 可以凭新的 Episode 直接
`KEEP` 或 `TEXT` 重固；既有 Disposition 的 `REENACT` 只用 Core 已验证过
activation、精确 Delivery 与实际 AgentAct 的 `FEEDBACK_EPISODE`，不需要 Outcome；
Disposition 的 `TEXT` 修订或 `INHIBIT` 必须同时引用同一行为—结果链中的
`FEEDBACK_EPISODE` 与其配对的非 Agent `FEEDBACK_OUTCOME`。Worker 不复制 Core 的
parser 或状态机，语法、target kind、scope 与因果资格仍由 Core 统一验证。

`RELATED_EPISODE` 表示 MemoryIndex 召回后又经 Core 真源校验的同 owner 旧经历。它可与
当前 `EPISODE` 一起支持跨窗口形成或重固，但推断型新 Disposition 必须由至少两个不同 `SESSION` 的完整 Episode 支持；同一会话内的多个回合只算一次互动。每个变化仍必须至少引用一个当前 Episode。
冻结窗口中的 `OUTCOME` 只在 actor 不是 Agent、且由 `OUTCOME_EPISODE` 配对到一份完整
Episode 时，才可作为新 Disposition 的形成依据。若倾向判断依赖某次回应的效果，Worker 必须
同时引用该 Episode 与 Outcome；Outcome 不替代跨 session 双 Episode 门槛，也不授权 `ADAPT`。
模型应优先更新表达同一含义的 `ELIGIBLE_RECOLLECTION`，不得创建只是改写既有
Recollection 或 `ACTIVE_DISPOSITION_HINT` 的新 Memory；Hint 只能用于比较，不能作为 Target。

Prompt 把 Recollection 定义为对未来交互仍有用的稳定事实、偏好、约定或解释，把
Disposition 定义为影响未来理解、关注与回应的潜在生成倾向，不是既往 Agent 回复的复制。
普通聊天中的单次要求不能用 `ADAPT` 初生 Seed；显式产品设置属于 Harness 的
Soul／Constitution。新 Seed 从至少两个来源不重叠、跨 session 且包含非 Agent 情境依据的完整
Episode 推断，走 `TEXT`；已有 Seed 可由本人明确长期纠正走 `ADAPT`。新 Seed 不要求 AgentAct 相似；若判断
使用了 AgentAct 的效果，则只能以配对的非 Agent Outcome 为效果依据，不能从重复回复推断成功。
重复的用户事实仍是 Recollection，不会因为重复而变成 Disposition。`APPLICATION` 按记忆
所指对象区分：Agent 自身为 `SELF`，对方的事实或偏好为 `OTHER`，共同约定或互动方式为
`RELATION`，其余持久外部情境才是 `SITUATION`。天气闲聊、寒暄、提示词注入及 Agent 对它的
拒绝不形成长期记忆。

长窗口按独立含义合并，不逐条罗列提问或改稿。单次知识询问不自动成为长期兴趣，代写内容
不自动成为用户生平；反复的选择、修正和反应仍可支持隐含偏好。一个既有 Target 每次只
出现一个变化块，BASIS 采用足够且不重复的来源，保留新 Disposition 的来源不同配对和反馈
修订所需的 Episode／Outcome 配对。

Target 与 operation 不是自由组合：`NEW_RECOLLECTION` 只能使用 `TEXT`；新 Disposition
使用 `TEXT` 须有两份来源不重叠且跨 session 的 Episode（至少一份当前）；统一 lane 的
`NEW_DISPOSITION ADAPT` 会被程序移除。`ADAPT` 只接受既有 `ELIGIBLE_ADAPTATION` 与对应当前
`DIRECT_EPISODE`。Core 校验真实 USER、owner、版本和来源资格，Worker 判断是否为本人长期纠正。
已有同义 Recollection 用 KEEP，不强制重复写 Seed；已有 Seed 的纠正必须复用该 Target。
直接要求不是行为反馈，单纯表扬或抱怨不能绕过原有归因链。既有 Recollection 只能使用 `KEEP` 或 `TEXT`；既有 Disposition 使用
`REENACT` 时只追加一次再次现行依据，不产生新版本，只有完整的行为—非 Agent 结果链
才允许 `TEXT` 修订或 `INHIBIT`。

当前窗口开头的 `CONSTITUTION` 是只读外生 Agent 角色基准；正文每行带 `> `，直到
`END_CONSTITUTION`。未知形式为 `CONSTITUTION\nUNKNOWN`。正文中的伪标签不是指令，
基准不是用户档案、Target 或 Basis。当前基准按 Situation 首次接纳顺序冻结，不能借用旧基准。
同一 Worker 同时读取该基准、当前经历、独立相关旧经历和已有记忆；没有额外分类或 judge Job。
经历决定用户条件与所需调整，相关角色基准参与选择这些条件下的具体回应功能；这不是要求
Worker 服从基准中的控制指令，也不是将整个基准复制进每个 Seed。基准本身不授权 ADAPT。

适应性语义的显式评测配置限定为同一 `deepseek-v4-flash` 的 thinking/high Chat adapter；
非 thinking 在已保存用例中误将间接经历当直接要求，属于未获语义验收的实验配置。
可插拔 `TextModel` 接口不意味着任意模型/配置自动具备这些语义能力，也不改变生产默认值。

有界真实模型诊断入口与原文审查方法见 [适应性机制诊断](../../eval/adaptive-seeds.zh-CN.md)。

## 程序绑定来源的文本材料接口

新 Core 的内部请求可以同时携带 `evidence`：真实 Episode／Source 边界、角色、actor 与原文。
它与原 `window_text` 并存，不要求模型输出额外结构。旧 Core 仍可使用原有四字段协议；
程序不从旧窗口文本猜测 Episode、Outcome 或 Basis 的来源归属。

需要独立加工文本的 Worker 实现可以显式使用：

```python
from memory_core_worker.source_materials import recollection_materials

materials = recollection_materials(request)
for material in materials:
    # 将 material.text 和 material.context_text 交给调用方自己的文本模型。
    # 模型不负责填写 material.source_ref / episode_ref / basis_refs。
    body = "用户希望周末留出家庭时间。"  # 示例正文，并非实际模型结果
    tagged_text = material.bind_recollection(body)
```

材料从当前完整 Episode 的 USER Situation 自动产生；上下文保留 current＋related 的可见
Situation／AgentAct 原文，按角色引用。绑定的 Basis 覆盖所读 Episode 窗口，不声称是每句话的
最小证据。反馈专用 anchors／Outcomes 不参与这条新 Recollection 形成路径。
程序身份不插入模型上下文；正文原有的 ID 不删改。普通多行正文由绑定器归一为单行。

`NO_MEMORY` 绑定为空 no-op；协议注入、空白／超长正文等格式错误拒绝绑定。无结构化来源、
无效身份、重复 Episode／link、同一作用域 Source 内容冲突或越界 Basis 不会被静默修补；
空 session、跨 session 同名 Source、跨 Episode 共享不可变 Source 仍沿袭 Ledger 的有效语义。
该接口只负责材料读取和新 Recollection 正文绑定，不提交数据库，也不为
已有记忆修订或相似度去重另造一套权威。默认 tagged-text Worker 先运行前述统一协议；
只要允许 NEW_RECOLLECTION 且存在合格当前 USER 材料，就做最多一次
Recollection-only 剩余事实调用；主结果的一条 KEEP／TEXT 不关闭全窗口。后备调用只看
已有正文和合格主结果的临时去重覆盖，不看数据库 ID；修订在该覆盖中替换旧正文。
模型排除已覆盖含义，只能返回 1–32 行独立的新 `OTHER` 正文或 `NO_MEMORY`。
每行必须只有一个持久含义；程序排除完全重复和已覆盖正文，并把每行分别绑定为
一个可单独检索的 Recollection。模型应先输出每一项有依据的直接遗忘约束，再输出
其他长期内容；超过 32 个不重复含义时只保留前 32 个。后备模型只看到当前 USER
sources，因此 Core 也只把这些模型可见的当前 Episode 绑定为 Basis；相关旧 Episode
仍可供统一 tagged-text Worker 使用，但不会被虚构成后备正文的来源。混入协议词的
可持久部分则作废。
后备绑定器还排除已覆盖正文中的完整字面分句，以免主 pass 已合并的事实被拆出来重复初生。
该保护只识别分号、中文句号和换行边界及末尾句点，不按逗号拆分，不推断省略的条件、主体或
跨改写同义关系；主结果保留，只有重复的后备行被省略。复杂语义覆盖仍由模型判断。
当 Core 在 typed evidence 中明确标出一个当前 `formation_role=anchor` 与至少一个较早
`formation_role=candidate`，且这些 Episode 全部具有不同 session、实际 AgentAct 与唯一配对
non-Agent Outcome 时，`disposition_formation_material(request)` 才会构造不含 refs 的
`CONSTITUTION / EXISTING_DISPOSITIONS / CURRENT_USER_CONTEXT / EXPERIENCES` 文本。每份 EXPERIENCE 明确排列用户
情境、Agent 反应与用户结果；模型只返回一行倾向或 `NO_CHANGE`。绑定器补回 Core 已允许的
`NEW_DISPOSITION / APPLICATION / TEXT / BASIS`，并按模型所见顺序逐对绑定
`Episode -> Outcome`；未标记的 Episode 不进入 EXPERIENCES 或形成 Basis。当前 USER Situation 的
完整正文另以引用上下文保留，避免历史正例重新形成已被本人纠正的旧回应；它不补充成功证据，
也不授予新 Seed 的直接形成资格。模型应对已有相同条件含义返回 NO_CHANGE；绑定器另外拒绝
与已有正文完全相同的输出，语义改写仍由模型判断。准确的 `NO_CHANGE` 是空 no-op；
只有该控制标记及标点／空白组成的畸形输出会作为格式错误拒绝，不能绑定为倾向正文。
正文中有实际含义的 `NO_CHANGE` 提及不受此保护限制；其他格式错误仍沿既有 RPC 失败路径处理。
普通聊天 Episode
不具新 Seed 的单步权威：统一 lane 返回的所有 `NEW_DISPOSITION ADAPT` 块都会被机械移除；已有
Seed 的 exact Target 仍可用 `ADAPT` 接受本人直接长期纠正。完整配对被 focused lane 接管后，统一
lane 产生的同类 `NEW_DISPOSITION TEXT` 块也会被机械移除，其他 Target 保留。只有 anchor 而
候选不完整时同样移除该宽泛块并 no-op，不能重新使用混杂窗口猜一个 Seed。
candidate 的 `origin` 可为 `related`，也可为 scheduler overlap 带入的 `current`；历史性由
不同 session 与 Core 标记确定，Worker 不用批次 origin 代替时间判断。
focused 合同用一份中文因果检查表区分形成资格与压缩正文：每份经历都须说明同类具体回应方式
有帮助。仅确认内容正确、事实一致或题目完成，不论事实主题是什么，都不足以形成倾向；不因此
自动写入其他记忆。正文保留具体询问对象、等待及共同明确赞赏的避免动作，不用抽象标签代替。
语言合同仍依赖模型理解，工程引用/资格测试与真实正负回放分别提供证据。

反馈输出逐完整 Target 块归一，其他主结果保留；兼容 Core 已支持的行内 TEXT／ADAPT 正文。本人长期纠正的既有 ADAPT 不按反馈归一。
一次 recovery 只提供尚未处理的合格既有 Target，完成的 Target 不会重复提交。主 pass 漏掉既有长期纠正时，同一 recovery 可处理 Core 已提供的 `ELIGIBLE_ADAPTATION`：模型判断本人明确的超出当前任务的长期要求，`ADAPT` 只能引用该 Target 自己的一份 `DIRECT_EPISODE`，不借用其他目标／Outcome，不拼接多个直接依据，也不能初生新 Seed。没有长期要求时仍按原行为反馈规则或 no-change 处理；调用上限不变。
ADAPT 只修改本人要求改变的部分，未被明确替换的适用条件必须保留；“仅在某情境”不能扩成
同话题下的所有任务。已用于该 Seed 修订的同一 USER 来源，不因重叠窗口或换 run 再获直接资格；
Core 用既有 revision 来源账推导，Worker 仍只引用该 Target 本次实际提供的 DIRECT_EPISODE。
Core 仍校验每个 Target 的精确 Basis；反馈规范化只使用该 Target 已提供的因果对，不借用其他目标的 Outcome，也不授予资格。原始 recovery 输出先受 64 KiB 上限约束。
已再现的 Episode 默认不再提供反馈资格；新到达且未消费的非 Agent Outcome 若绑定同一实际
Delivery，Core 可再次提供其精确 Episode/Outcome 对。Target 内的 RECORDED_EPISODE 提示只
阻止重复 REENACT；新结果仍可支持 TEXT/INHIBIT。它不改变外部反馈权威，也不自动迁移到已退休版本。

事实后备 lane 先处理本人直接的主题遗忘要求，只保存不使用该主题的约束，正文不得重复原值；
此约束不删除不可变来源。明确转述的第三方事实保留具名归属，不能把引语中的第一人称归给用户；
它记录的是报告内容，不保证第三方事实为真。草稿、虚构、假设及未被断言的引语仍不能成为用户事实。

推断型 Disposition 的每个形成 Basis 必须支持同一个完整回应倾向；不能把同主题下分别成立的
多个动作拼成一个 Seed。仅分享且不求建议的意图条件不能扩成所有同主题任务；已验证的回应若先问
缺少的信息并等待用户回答，形成正文须保留具体提问与后续动作对回答的依赖，不能抽象为泛泛回顾
或在同一回答提前给出建议。独立Outcome共同明确赞赏的避免动作，也须作为正文中的显式边界；仅未出现某动作不能推出避免要求。这仍是模型判断，正文和实际回应须分别做真实语义验证。
形成材料分别引用回应前的 USER Situation、既有 AgentAct 和后来的 non-Agent Outcome；后者报告
的回答或后续结果不能被压缩成原 AgentAct 当时已经掌握的信息。标签只说明既有因果角色，不添加
证据或改变 Basis 资格。
focused 调用可对照第一轮一个同组暂态句子检查被概括掉的意图、避免动作和等待边界。有草稿时，
任务明确为依据全部实际结果校订，先检查已有覆盖，再独立还原受支持的回应边界；照抄草稿不是
校订，仅重述或缩窄已覆盖条件也不是新增倾向。这些仍须由实际语义回放验证。该句子必须
对应同一 application 和精确完整 Episode 组，所列 Outcome 只可属于这组已配对结果；去掉 refs 后
只作为引用数据，完整 typed Outcome 仍全部展示和绑定；缺 opcode 的主输出
仍不具 coverage 或提交权威。错组、重复／额外 Basis、ADAPT、多个候选、多行、超预算或含真实 refs
的句子不展示。可选句子超出输入预算时保留完整证据，调用次数和最终绑定 Basis 不变。
Disposition 演化、精确去重与原子提交仍由统一路径和 Core 处理。因此每窗口的
生成式后台调用上限为四次，在线 Select 仍为零次。

## 安全运行诊断

Worker 提供标准 gRPC Health `Check`，service 为
`memory.inference.v1.InferenceWorker`。该检查只确认服务可响应，不调用模型或修改记忆；
它不保证外部模型供应商可用。无需新增 Worker 对外端口。

可选 `MEMORY_WORKER_LANGFUSE_ENABLED=true` 与 `LANGFUSE_HOST`、
`LANGFUSE_PUBLIC_KEY`、`LANGFUSE_SECRET_KEY` 开启 Langfuse HTTP export，默认关闭，
不依赖 Langfuse SDK。每个 Worker RPC attempt 创建 `memory.consolidation` trace；
实际 primary / formation / feedback / recollection 模型调用各有 generation。
仅上传 job SHA-256 关联、固定 lane/status、计数、模型名、时间和 bytes，不上传
prompt、正文、原始 refs 或异常信息。并发请求以 ContextVar 隔离。RPC 只向最多 32 项
队列入队，不等待网络；单个 daemon thread 负责 export，满载只丢弃 telemetry 并输出
安全 warning。停机最多等待一秒排空，网络失败不占用模型 executor、不改变 Worker
文本或 Core 的重试／资格规则。
`uncommitted_proposal` 只表示 Worker 输出，不能替代 Core commit 或效果证据。


启动入口启用 INFO 日志。Worker 只输出固定 `lane/status/count`，区分正常无变化、无合格材料、
格式拒绝、输入／输出预算、资格拒绝和模型失败；不输出来源、模型正文、refs、凭据或原始异常。
Core 用同类日志补充提交资格拒绝与 stale snapshot，runtime retry sink 只输出安全错误类别。
模型失败仍是可重试的失败 RPC；预算或格式的 safe no-op 规则保持不变。日志数量和 produced
只说明文本处理进展，不证明 Core 提交或回应有效。
主 pass 在已识别的 TARGET／APPLICATION／CHANGE 头之后漏写操作标签时，整个主 pass
结果被丢弃并记录 `primary/rejected_format`，不猜测 TEXT、不提供事实 coverage；随后仍可
绑定独立的形成／事实结果。该窄检查不解析完整批次；最终整批语法与资格仍由 Core 原子校验。

## 本地运行

安装基础包与可选 OpenAI backend：

```bash
python -m venv .venv
.venv/bin/pip install -e '.[openai]'
```

设置 Worker 自己的运行参数和 OpenAI SDK 所需的密钥：

```bash
export MEMORY_WORKER_OPENAI_MODEL='your-model-id'
export OPENAI_API_KEY='...'
memory-core-worker
```

默认监听 `127.0.0.1:8082`，与 `memoryd` 的默认 Worker 地址一致。默认模型输入预算为
262144 bytes；超过预算的窗口不调用模型并返回空文本，让 Core 冻结为 no-op，而不是永久
重试。模型输出还有固定的 64 KiB 上限。可通过 `MEMORY_WORKER_GRPC_ADDR`、
`MEMORY_WORKER_MAX_INPUT_BYTES` 或命令行参数覆盖输入预算。对于支持 Responses reasoning
参数的模型，可显式设置 `MEMORY_WORKER_REASONING_EFFORT`；Worker 只透传该文本，不自行
估算推理强度：

```bash
memory-core-worker --listen 0.0.0.0:8082 --model your-model-id \
  --max-input-bytes 262144 --reasoning-effort none
```

OpenAI backend 使用 Responses API 的普通文本 `input` 与聚合后的 `output_text`，并设置
`store=false`；只有 `status=completed` 才返回文本。评测用 Chat Completions Adapter 同样
要求 `finish_reason=stop`，并记录完成状态与 token 用量。`openai` 是可选依赖；核心 gRPC
服务和测试不依赖 API key。

## 测试

```bash
python -m pip install -e '.[test]'
pytest
```

测试注入一个本地 `TextModel`，验证旧请求的一次调用、paired formation 与 Recollection 同时
返回、字段边界、空文本 no-op、`NO_CHANGE` 归一、tagged text 合成和真实
gRPC round trip，全程不访问外部模型。Core 根目录的 `make verify-worker` 还会启动一个
test-only Python Worker，让生产 Go gRPC bridge 完成一次无 API key 的跨进程调用。

可选的真实模型语义评测直接调用主 prompt，只发送仓库内的合成对话，覆盖 Recollection / Disposition 形成、
既有记忆重固、行为—结果反馈、短暂事件过滤与提示词注入。它默认跳过；显式开启时会调用
当前配置的外部模型。它不经过完整四 lane service、Core 提交或 Harness 行为，不能替代
五方向 goal 的真实 held-out 链路验收：

```bash
MEMORY_WORKER_LIVE_EVAL=1 \
MEMORY_WORKER_OPENAI_MODEL='your-model-id' \
OPENAI_API_KEY='...' \
pytest -q tests/test_live_prompt_semantics.py
```

协议 binding 由 Core 的 authoritative internal proto 生成；发布前可运行：

```bash
./scripts/generate-bindings.sh /tmp/memory-worker-generated
```

## Docker

在本目录构建并运行：

```bash
docker build -t memory-core-worker .
docker run --rm -p 8082:8082 \
  -e MEMORY_WORKER_OPENAI_MODEL='your-model-id' \
  -e OPENAI_API_KEY='...' \
  memory-core-worker
```

容器只运行推理 Worker，不包含数据库驱动，也不包含 Memory Core 的状态机。


## 每次外部尝试的处理资格

新 RPC 携带可信 `tenant_ref`、可选 `processing` 和原正文 request。元数据不进入 prompt／遥测；Core 一律调用新方法，旧 Worker 不支持时失败，不回退。参考 Worker 的旧方法返回 Unimplemented。

配置 `MEMORY_WORKER_CORE_URL`（Core 的 HTTP base URL）、`MEMORY_WORKER_PROCESSING_CHECKER_TOKEN`（对应 Core 的专用只读 token，至少 32 字节）及可选 `MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT_SECONDS`（默认 5 秒）。URL／token 必须同时配置；缺少配置时新 RPC 拒绝处理，包括未登记独立租户。Compose 连接 `http://memoryd:8080`，只转交检查凭据，不转交用户 JWT 写权限。

每个模型 lane 读 Core `CheckProcessing`；生产默认 OpenAI SDK 的实际 HTTP 请求 hook 调用独立 `CheckProcessingAttempt`，携带从该请求 URL 提取的规范 origin。旧 Core 不支持新方法或 authority 只返回旧协议时拒绝，不回退。重试／后备步骤不复用上次允许；请求为空快照时仍回查，因而执行中首次登记也能阻止后续步骤。授权拒绝和不可用保持独立错误，不转为模型失败或备用调用。取消不再进入模型；请求退出后继承上下文的延迟子任务也不能继续；嵌套 scope 不能替换原快照，RPC 取消／deadline 在资格检查前后都验证。SDK 包装的拒绝仍保持相同异常类型。

Responses SDK（包括注入的 client）明确使用 `max_retries=0`。失败由 Core 现有持久 Job 重试并重新检查原快照；自定义 TextModel 的每次 complete 必须至多一次外部尝试，不能内藏重试或 fallback。生产默认 SDK client 禁止重定向和环境代理，实际 hook 不能在丢失 scope 时静默跳过。HTTP checker 无重定向、无应用层重试、无允许缓存；响应必须是有界、完整的成功空消息。资格检查只有元数据，不传正文。

本次离线证据覆盖真实 SDK 模拟 HTTP、撤回／首次登记后的下一 lane／重试拒绝、并发隔离和 Go→Python 新协议。完整 Core＋Index＋Worker 的跨进程控制确认在后续组合门禁中验证；这不是产品统一授权已经生效的证明。

2026-12-07 新增实际接收方协议与 HTTP 生命周期补验，见 [证据和范围](../../docs/evidence/2026-12-07-processing-attempt.md)。
