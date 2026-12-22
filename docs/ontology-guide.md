# RAGFlow 本体（Ontology）使用指导

面向**第一次接触本体**的使用者：从概念、方法论到每个按钮怎么用。只写当前分支（`ontology`）里已经能用的功能。

> 截图是英文界面；正文用「中文名（英文原文）」对照，菜单和按钮在中文界面下显示中文。

---

## 0. 先看流程

```
写 3–5 个能力问题（模型必须能回答什么）
        ↓
建 TBox：类 → 关系 → 属性 → 继承 → 别名 → 规则 →（可选）具化类
        ↓
检查「问题（Issues）」→ 保存草稿 → 模型与版本 → 发布（Publish vN）
        ↓
知识库文档重新编译 → 生成 ABox（实体行、关系行）
        ↓
实例与断言 → 结构漂移 / 运行检测 → 审核断言 → 看编译质量 → 补声明 → 应用并重编译
        ↓
对话设置 → 知识层 绑定模型 → 提问（引导模式 / 直答模式）
```

一句话记住边界：

- **TBox**（类、属性、关系）= **声明**，不存实例；发布后是只读快照。
- **ABox**（实体行、关系行）= 按 TBox 从文档里抽出来的**断言**，每条带原文引文。
- **文档** = 证据：有文档语料时本体只负责「指导检索、把答案拉回原文」，不能替代证据；没有文档语料时，知识层就是答案面。

---

## 1. 概念：先把词说清楚

### 1.1 TBox、ABox、知识图谱分别是什么

用一张表来类比：

| 类比 | 本体里的名字 | 在本系统里是什么 |
|---|---|---|
| 表的**字段定义与约束** | **TBox**（Terminological Box，术语盒） | Ontology 编译模板里的类、关系、属性、继承、规则；发布后是 v1、v2… 快照 |
| 按字段定义**填出来的行** | **ABox**（Assertion Box，断言盒） | 编译文档后写进知识库的实体行、关系行（带原文引文和来源 chunk） |
| 写这些行的**原始材料** | 文档语料 | 知识库里的普通 chunk |

**TBox 是「世界上有哪些类、类之间怎么连、类上有哪些属性」，不包含任何具体事实。** 例如 TBox 说「person 可以 born_in place」；ABox 说「james joyce born_in galway」。

**和知识图谱（KG）的区别**：

| | 知识图谱（KG） | TBox（本体的声明层） |
|---|---|---|
| 内容 | **实例/事实**：具体节点和边 | **Schema/规则**：有哪些类、哪些关系、继承与约束 |
| 例子 | 「乔伊斯 born_in 都柏林」 | 「person born_in place」 |
| 作用 | 存和查事实 | 控制：把问题词映射到类/属性、展开继承、校验关系端点 |

RAGFlow 的 ontology 同时有这两层：TBox 是**控制器**（不做向量召回，只负责收窄/导航/校验）；ABox 是「按 schema 编译出来的 KG 实例」。和通用 KG 系统的差别：

- **不是独立图数据库**：ABox 存在文档引擎的 chunk 行里，检索通过过滤和遍历完成，不维护单独的图存储。
- **不引入 SPARQL / OWL 全量语义 / 推理机**：只支持声明的类、属性、继承、domain/range、`via` 具化等。
- **答案必须落回证据**：有文档语料时，本体只负责指导检索、把答案拉回原文 chunk，不能替代证据（无文档语料时知识层才是答案面）。

### 1.2 TBox 的组成：每个字段到底控制什么

| 概念 | 一句话解释 | 当前模板里的例子 | 它影响什么 |
|---|---|---|---|
| **类（Class / Entity）** | 一类东西 | `person`、`organization`、`place` | 抽取时按它归类；检索/问题按它过滤 |
| **继承（Parent）** | 父类，`子 → 父` | `person` 的父类是 `agent` | 查询/检索时向下展开（查 `agent` 包含 `person`） |
| **对象关系（object property）** | 类到类的关系 | `born_in: person → place` | 图上的一条边；检索时可以按关系多跳 |
| **数据类型属性（datatype property）** | 类上的字面量字段 | `person.birth_date: date` | 不画边，挂在类的实例上；过滤和展示用 |
| **定义域 / 值域（domain / range）** | 关系的起点类和终点类 | `founded_by`：domain `organization`，range `person` | 校验抽取出来的关系端点是否合法 |
| **别名（aliases）** | 同义词，`\|` 分隔 | `person` 的别名 `person\|human` | 问题识别（能力问题自动派生）与检索匹配 |
| **规则（Rule）** | 给抽取器的**抽取指令** | `born_in` 的规则：`Direction: person -> place. Birthplace only, not residence.` | 进入编译提示词，决定模型怎么抽 |
| **具化类（via / Reified by class）** | 把「带属性的关系」提升成一个类 | 见下面 1.2.1 | 声明形状；不新增存储、不改编译器 |
| **数据类型（datatype）** | 属性的字面量类型 | `string / list / int / integer / float / number / bool / boolean / date` | 校验与抽取 |

#### 1.2.1 「具化类（Reified by class / via）」到底是什么

普通关系是**二元**的：`person → place`。但有些事实是**多元**的，关系本身还带属性：

> 「Alice 在 2026-05-01 以 reviewer 身份批准了合同 C，附条件 X。」

日期、角色、条件、审批人这些信息挂不到 `person → contract` 这条边上。做法是把「审批」这个**事件**提升成一个**类**：

1. 新建类 `approval`，属性：`approver: person`、`contract: work`、`role: string`、`approved_on: date`、`condition: string`。
2. 在关系 `approved_by` 上，把 **具化类（Reified by class）** 设为 `approval`。
3. 编译时，`approval` 的实例就是一条普通的 entity 行（带这些属性），不需要新的列或新的存储。

要点：

- `via` 是**声明形状**，告诉读者/导出契约/检索「这条关系由哪个类具化」；它**不改变**编译器（实例还是普通实体行）。
- `via` 必须是**已声明的类**，否则会出现 `via_undeclared_class` 问题（阻断发布）。
- 只在「关系本身需要携带属性/角色/时间」时才用；普通二元关系不要加 via。

### 1.3 能力问题（Competency Questions）

**来源**：本体工程里的 *competency questions* ——「这个本体**必须能回答**的问题清单」，用来检验本体和语料够不够用。

在 RAGFlow 里：

- 一条能力问题 = **一句自然语言问题** + 它的**必需元素**（`class:x`、`relation:a->b`、`property:a.f`；前缀 `?` 表示可选）。
- 必需元素由**问题文本自动识别**（输入问题时自动填充；可手改，或从候选 chips 点选）。
- 「运行检测（Run check）」用编译数据逐条判定：`✓` 有行 / `✗` 声明了但零行或未声明；**覆盖度 = 满足的必需元素 / 必需元素总数**。
- 发布检查：覆盖度 `< 60%` 是 blocker，`< 80%` 是 warning；问题没有必需元素或没有测量快照是 warning。

**关于名字**：入口按钮原来叫 `Questions`，太泛，已改为 **`Competency questions`**（中文「能力问题」）。

### 1.4 结构漂移（Schema drift）

**Drift = 编译出来的数据（ABox）和声明（TBox）对不上的部分**：

- 数据里出现、模板**没声明**的类；
- 模板声明了、但语料里**零实例**的类；
- 模板声明了、但**零断言**的关系；
- 被声明**拒收**的关系（domain/range 不合法，编译器记成 `dropped_relation`）。

在「实例与断言」页点 **结构漂移（Schema drift，原 Drift）** 打开右侧面板，点 **运行检测（Run check）** 扫描已编译行并与当前声明比较，写一份测量快照。**面板上的每一行描述的是已发布版本（测量时的快照）**；面板里的修复动作写进**草稿**，发布并重编译后才会变（见 8.2）。

### 1.5 草稿、已发布、测量快照：三个版本别混

| 名词 | 是什么 | 谁读它 |
|---|---|---|
| **草稿（draft）** | 模板的工作副本，你在编辑器里改的就是它 | 编辑器、保存、漂移面板的修复动作 |
| **已发布版本（published vN）** | 发布时冻结的不可变快照 | **编译器**（重新编译文档时读它）、检索时「跟随已发布版本」 |
| **测量快照（insight）** | 对某个数据集「运行检测」时生成的快照（drift + 覆盖度，带版本号和时间） | 结构漂移面板、能力问题页、发布检查 |

对应到界面提示：

- **未发布的修改（Unpublished changes）**：草稿和已发布版本不一致。
- **草稿有未发布的改动…**（黄条）：编译只读已发布版本，所以只重编译不会变，必须先发布。
- **过期（stale）**：已发布版本已经变了，但这份测量还是旧版本的。

### 1.6 动作、契约、绑定、MCP、门禁、审计

**动作（Action）** 不是「按钮」，而是**知识里声明的一件事**：模型里 `action` 类的实例（一条普通 ABox 实体行，额外带一份**契约**）。它回答「这个知识库/模型能做什么事、谁批准、前提是什么、做了会怎样」。

**契约（Contract）** 固定 6 个字段，每个值带原文引文（证明是从文档读出来的）：

| 字段 | 含义 | 特别说明 |
|---|---|---|
| `authorization` | 谁批准才能执行 | 唯一允许「文档明确说不需要批准（explicit_none）」的字段；**缺失 = 未知，不是无限制** |
| `preconditions` | 执行前必须满足什么 | 有前置条件 → 需要确认 |
| `atomic_effects` | 执行会造成什么变更 | 影响面 |
| `follow_ups` | 执行后必须做什么 | 后续动作 |
| `failure_policy` | 失败怎么办 | 回滚/告警等 |
| `audit_required` | 是否必须审计 | — |

**绑定（Binding）**：把动作接到一个**外部工具**——MCP 地址 + tool 名 + 参数映射 + 三个开关（`启用 Enabled`、`只读 Read only`、`允许 Agent 调用 Agent may call it`）。没有绑定 = 动作只能被读，不能被调用。

**MCP（Model Context Protocol）**：外部工具服务的标准协议。「动作」页顶部的 `MCP 地址` 就是这些服务的 URL（每行一个，第一行默认）。**执行动作 = 通过 MCP 调外部工具**，不是改 RAGFlow 的数据。

**四道门禁（全部在服务端判定）**，判定取最严格的一个（`refuse > manual > confirm > allow`）：

| 判定 | 含义 | 谁能继续 |
|---|---|---|
| `allow` | 全部通过 | Agent 可以直接执行 |
| `confirm` | 需要人工确认（如契约写了授权/前置条件） | 人确认后执行；问答路径视为不可调用 |
| `manual` | 必须由人来操作（未绑定、绑定未启用、未标只读、缺授权、全局开关关闭等） | Agent 不能调 |
| `refuse` | 硬拒绝（动作不存在、模板未发布、工具不可用） | 谁都不能调 |

**审计（Audit）**：记录**每一次尝试**（包括被门禁拒绝的），带判定与理由；用于追责和排障。

**和 Palantir 的 Action 的区别**：

| | Palantir Foundry 的 Action | RAGFlow 的 Action |
|---|---|---|
| 本质 | **写操作**：对对象做编辑/创建/关联，执行后写回数据 | **知识声明 + 外部工具调用**：动作是从文档里抽出来的一类实体（带契约），执行时通过 MCP 调外部工具 |
| 数据流 | 读写 Foundry 里的对象数据 | 不修改 RAGFlow 的数据集/ABox；只产生审计记录 |
| 安全模型 | 权限 + 校验 + 审批 + 审计 | 服务端四道门禁 + 判定理由 + 审计；契约缺失按「未知」处理（最严格） |
| 适用场景 | 业务数据写回与流程 | 问答/检索时判断「这件事能不能做、要不要人确认」，并调用已绑定的外部工具 |

---

## 2. 方法论：怎么从业务问题做出一个能用的 TBox

### 2.1 五步法

1. **先写能力问题（3–5 条）**，不要先画图。问题就是验收标准，例如：
   - 「这个人是谁？生于何时、逝于何时、出生地在哪、以什么为业？」
   - 「这个机构何时成立、由谁创办、总部在哪、属于什么行业？」
   - 「这份合同金额多少、由谁签署、供应商是谁？」
2. **从问题里取词**：
   - 名词 → **类**（person / place / contract / vendor）
   - 动词/介词短语 → **对象关系**（born_in、signed_by、founded_by）
   - 形容词/数量/时间 → **数据类型属性**（birth_date: date、amount: number、area: float）
3. **补约束**：关系的 domain/range、属性的 datatype、共同父类（继承）、别名。
4. **写规则（Rule）**：只写抽取器容易搞错的事——方向、范围、命名约定（如「Direction: person -> place. Birthplace only, not residence.」）。
5. **保存 → 发布 → 重新编译 → 运行检测**：看 Issues（声明错误）、结构漂移（数据与声明不一致）、能力问题（覆盖度）与编译质量，然后迭代。

### 2.2 判断准则：什么时候加什么

| 遇到的情况 | 加什么 | 不要做什么 |
|---|---|---|
| 问题里反复出现的一类东西 | 加一个**类** | 不要为每个实例建类 |
| 两类东西之间有动作/归属 | 加一条**对象关系**（填 domain/range） | 不要把关系塞进 description 文本 |
| 类上需要按值筛选/展示的字段 | 加**数据类型属性**（选 datatype） | 不要给每个属性建一个类 |
| 两个类有共同性质，想统一查 | 加**父类**（继承） | 不要重复声明相同的字段 |
| 同一个东西有多个叫法 | 加**别名（aliases）** | 不要建两个近似类 |
| 关系本身带属性（时间/角色/条件） | 声明一个**具化类**，关系填 `via` | 不要给二元关系硬加属性 |
| 抽取器总抽错方向或范围 | 写 **Rule** | 不要把规则写成描述 |
| 数据里出现了未声明的属性 | 质量总账里「补一条声明」 | 不要直接改数据 |

### 2.3 一个完整例子（合同审批）

1. **能力问题**：
   - CQ-1：每份合同的金额、签署日期、签署人是谁？
   - CQ-2：合同对应的供应商是哪家？
   - CQ-3：这份合同由谁批准、什么时候批准、批准条件是什么？
2. **类**：`contract`、`vendor`、`person`、`approval`；继承 `party ← person, vendor`（可选）。
3. **关系**：
   - `signed_by: contract → person`
   - `vendor_of: contract → vendor`
   - `approved_by: contract → person`，**具化类 = `approval`**
4. **属性**：
   - `contract.amount: number`、`contract.signed_on: date`
   - `approval.approved_on: date`、`approval.role: string`、`approval.condition: string`
5. **规则**：
   - `signed_by`：`Direction: contract -> person. Signer only, not approver.`
   - `approved_by`：`Direction: contract -> person. The approver, not the signer.`
6. **能力问题元素**（自动识别后检查）：CQ-1 → `class:contract | property:contract.amount | property:contract.signed_on | relation:contract->person`；CQ-3 → `class:approval | property:approval.approved_on | relation:contract->person`。
7. **保存 → 发布 → 编译 → 运行检测**：若 `approval` 没抽出来，能力问题会显示 `Declared, no rows`，质量总账会把 `approval.approved_on` 列为未声明/未填充；改 Rule/描述后重新发布并编译。

### 2.4 迭代闭环与常见误区

- **只改草稿不生效**：必须「发布 → 重新编译」；编辑器黄条就是在说这个。
- **先有声明，才有断言**：未声明的属性/类会被编译器拒收（`dropped_relation`）或不计入覆盖。
- **别名和规则不是可选项**：别名决定问题能不能命中；规则决定抽取器抽得对不对。
- **不要用「具化类」解决普通二元关系**：只有关系本身带属性时才用。
- **Drift 不是「数据错了」**：它只是数据与声明不一致，修声明或修规则都可能对。

---

## 3. 术语表（Glossary）

| 术语 | 解释 |
|---|---|
| **TBox** | 声明层：类、关系、属性、继承、规则；= Ontology 模板的 `entity`/`relation` 配置 |
| **ABox** | 断言层：编译出的实体行/关系行，带引文与来源 chunk |
| **声明 vs 断言** | 声明是「允许有什么」，断言是「实际抽到了什么」 |
| **类 / 实体（class / entity）** | 一类东西；在 ABox 里是一条 `knowledge_graph_kwd=entity` 的行 |
| **对象关系（object property）** | 类到类的关系（画布上的边） |
| **数据类型属性（datatype property）** | 类上的字面量字段（不画边） |
| **domain / range** | 关系的起点类 / 终点类 |
| **继承（parent / subClassOf）** | 类之间的父子关系 |
| **别名（aliases）** | 同义词，用于问题识别与检索匹配 |
| **规则（Rule）** | 给抽取器的抽取指令 |
| **具化类（via / Reified by class）** | 把带属性的关系提升成一个类 |
| **能力问题（Competency question）** | 「模型必须能回答的问题」+ 必需元素；覆盖度 = 满足/必需 |
| **结构漂移（Schema drift）** | 数据与声明不一致的部分（未声明类、零实例类、零断言关系、被拒收关系） |
| **测量快照（insight）** | 一次「运行检测」的结果（drift + 覆盖度 + 版本 + 时间） |
| **草稿（draft）** | 模板的工作副本，编辑器改的是它 |
| **已发布版本（published）** | 不可变快照，编译器读它 |
| **过期（stale）/ 未发布修改（draft pending）** | 测量落后于已发布版本 / 草稿与已发布版本不同 |
| **忽略（dismiss）** | 对某类漂移的显示决定（带原因，可恢复），不改数据也不改模板 |
| **问题（Issues，原 Rules）** | 编辑器里的声明校验问题列表（阻断保存） |
| **缺陷（Pitfall）** | 后端图构建时发现的声明问题（如 via 未声明、父类悬挂、冗余父类） |
| **编译质量（Compile quality）** | 数据集 Ontology 视图的质量总账：未声明 / 被拒 / 无类 / 缺陷 / 未被使用 |
| **契约（contract）** | 动作的 6 个字段：authorization / preconditions / atomic_effects / follow_ups / failure_policy / audit_required |
| **动作（Action）** | `action` 类的实例 + 契约 |
| **绑定（Binding）** | 动作 → MCP 地址 + tool + 参数映射 + 开关 |
| **MCP** | Model Context Protocol，外部工具服务的协议 |
| **门禁（Gate）** | 服务端四道判定：allow / confirm / manual / refuse |
| **审计（Audit）** | 每次执行尝试（含拒绝）的记录 |

---

## 4. 入口

| 入口 | 路径 | 用途 |
|---|---|---|
| 工作室（Studio，主导航） | 左侧导航 → Studio → 找到 Ontology 模板组 | 进入 TBox 编辑器 |
| TBox 编辑器 | `/compilation-templates/edit-next/<group_id>` | 编辑类/属性/关系，保存草稿 |
| 数据集编译页 | 知识库 → 编译（Compilation）→ 左侧 Artifacts → **本体（Ontology）** | 看 ABox 编译结果与质量 |
| 对话设置 | 对话 → 设置 → **知识层（Knowledge layer）** | 把本体绑定到检索 |

TBox 编辑器顶部有四个工作台入口：「实例与断言」、「能力问题」、「动作」、「审计」，以及「导出」、「模型与版本」。

---

## 5. TBox 工作台

![TBox 总览](ontology-guide/01-tbox-overview.png)

### 5.1 顶栏按钮

| 按钮 | 作用 |
|---|---|
| **返回（Back）** | 返回进入编辑器前的页面（Studio 列表 / agents） |
| **撤销 / 重做**（图标） | 仅本体模板：对 `entity`/`relation` 两个区块做撤销/重做 |
| **未保存改动**（黄字） | 有未保存改动时出现；点底部「保存」写入草稿 |
| **实例与断言（Instances & assertions）** | 打开 ABox 页（本模型的实体/关系断言、结构漂移、审核） |
| **能力问题（Competency questions）** | 打开能力问题页（覆盖度测量、问题管理） |
| **动作（Actions）** | 打开动作绑定页（MCP 地址、工具绑定、执行尝试） |
| **审计（Audit）** | 打开动作审计页（每次执行/拒绝记录） |
| **导出（Export）** | 导出契约（Markdown / JSON / 实例 JSONL） |
| **模型与版本（Models & versions）** | 模型与版本面板：版本 / 发布 / 停用 / 提交评审 / 影响面 |

### 5.2 左侧二级栏、顶部设置条、画布、左侧 rail

| 项 | 作用 |
|---|---|
| **配置（Configuration）** | 表单 + 画布编辑（默认） |
| **JSON** | 只读 JSON 预览（看模板当前完整配置） |
| 折叠按钮（侧栏顶部） | 收起二级侧栏，给画布腾空间 |
| **名称（Name）** | 模板名 |
| **模板（Template）** | 模板类型（这里是 `Ontology`） |
| **更多设置 / 收起设置** | 展开/折叠「描述」「全局规则」「重新切分解析输出」 |
| **自动排列（Auto arrange）** | 自动排布节点（仅界面效果，坐标不写入模板） |
| **拖拽节点 / 拖拽边点** | 移动实体；把实体边缘圆点拖到另一个实体创建关系；位置不保存 |
| **图例** | Relation（实线带箭头）、Inheritance (parent)（虚线） |

![更多设置展开](ontology-guide/06-tbox-more-settings.png)

左侧 rail（实体 / 关系 / 问题）：

| 控件 | 作用 |
|---|---|
| **实体（Entities）** | 类列表（数字是属性数）；点击选中 |
| **+ 实体（+ Entity）** | 新建类 |
| **关系（Relations）** | 关系/属性列表（`domain → range`；多端点标注 `not drawn: several endpoints`） |
| **+ 关系（+ Relation）** | 新建关系/属性 |
| **问题（Issues，原 Rules）** | 声明校验问题列表（见 5.4） |

![关系 tab](ontology-guide/04-tbox-relations-tab.png)

### 5.3 右侧详情面板：每个字段怎么用

**选中实体（类）时**：

![选中实体](ontology-guide/02-tbox-entity.png)

| 字段/按钮 | 怎么用 | 例子（当前模板） |
|---|---|---|
| **Type** | 类的唯一名字，**被 domain/range/父类/别名引用**；改它要同步改别处 | `person` |
| **显示名（Label）** | 给人看的名字；问题识别与抽取提示会用到 | `Person` |
| **描述（Description）** | 这个类是什么；进抽取提示，也展示给读者 | `A human individual (author, athlete, official, artist, historical figure).` |
| **父类（Parent class）** | 继承；检索/查询会沿继承展开 | `agent`（`person`、`organization` 都是它的子类） |
| **别名（Aliases）** | 同义词（`\|` 分隔），问题识别与检索匹配用 | `person \| human` |
| **规则（Rule）** | 给抽取器的指令：只写容易错的事 | `Declare instances as person or organization, never as agent.` |
| **这个实体的属性** | 以该类为 domain 的关系（`type → range`）和数据类型属性 | `born_in → place`、`birth_date: date` |
| **+ 属性（+ Attribute）** | 加一个数据类型属性（名字 + 数据类型） | `birth_date: date` |
| **删除实体（Delete entity）** | 从**草稿**删除这个类；指向它的关系会变成悬空端点（Issues 会报） | — |

**选中关系（属性）时**：

![选中关系](ontology-guide/03-tbox-relation.png)

| 字段/按钮 | 怎么用 | 例子 |
|---|---|---|
| **Belongs to** | 只读显示 `domain → range` | `organization → person` |
| **Type** | 关系名 | `founded_by` |
| **别名（Aliases）** | 同义词（`\|` 分隔） | `founded_by \| founded` |
| **属性种类（Property kind）** | `object`：类到类（画边）；`datatype`：类上的字面量（不画边） | `object` |
| **定义域（Domain）** | 起点类；多个用 `\|` | `organization` |
| **值域（Range）** | 终点类（object）或数据类型（datatype） | `person` |
| **具化类（Reified by class / via）** | 关系本身带属性时，填具化类（见 1.2.1）；必须是已声明类，否则 `via_undeclared_class` | 例：`approved_by` 的 via 填 `approval` |
| **描述 / 规则（Description / Rule）** | 描述 + 抽取指令 | `Direction: organization -> person.` |
| **删除属性（Delete property）** | 从**草稿**删除这个属性声明 | — |

**关于「具化类」的使用场景**：

- 需要给关系挂属性（时间、角色、条件、审批人）→ 新建具化类（如 `approval`），把这些字段作为它的属性；关系填 `via = approval`。
- 只是普通「A → B」关系 → **留空**。
- 具化类本身要像普通类一样声明属性、写规则，否则抽取器不会去填它。

### 5.4 「问题（Issues）」是怎么工作的

![问题 tab](ontology-guide/05-tbox-rules-tab.png)

**它是什么**：对当前**草稿**的声明做结构校验，**实时**（每次编辑都重算）显示问题列表。校验规则是后端保存校验（`ValidateTemplatePayload`）的镜像，所以保存前就能看到。**只要有 1 条问题，底部「保存」按钮就被禁用**（后端保存也会拒绝）。

**它校验什么**（点击一条会选中对应元素，便于定位）：

| 代码 | 含义 |
|---|---|
| `no_entity` | 模板至少要声明一个类 |
| `entity_without_type` / `duplicate_entity` / `entity_without_description` | 类缺名字 / 重名 / 缺描述 |
| `unknown_parent` / `cyclic_parent` | 父类未声明 / 继承成环 |
| `property_without_type` / `duplicate_property` / `property_without_description` | 属性缺名字 / 重名 / 缺描述 |
| `invalid_kind` | 属性种类不是 object/datatype |
| `missing_domain` / `unknown_domain` | 缺 domain / domain 不是已声明的类 |
| `missing_range` / `unknown_range` | 缺 range / range 不是已声明的类 |
| `enum_on_object` / `required_on_object` | 把枚举/必填写到了 object 属性上 |
| `unsupported_datatype` | datatype 不在支持列表（string/list/int/integer/float/number/bool/boolean/date） |

**它不包含什么**：更深的声明问题（如 `via_undeclared_class` 具化类未声明、`dangling_parent` 悬空父类、`redundant_parent` 冗余父类、`single_child_parent` 等）由后端图构建/发布检查以**缺陷（pitfall）**形式给出，不在这里实时显示；它们会在「发布」检查或编译质量里出现并阻断/警告。

**怎么修**：点列表里的问题 → 画布选中对应元素 → 在右侧面板改（补名字/补 domain/改父类/删重复项）→ 列表实时消失 → 保存。

### 5.5 底部

| 按钮 | 作用 |
|---|---|
| **返回（Back）** | 放弃当前编辑并返回 |
| **保存（Save）** | 保存为草稿（**不发布**）；有 Issues 时禁用 |

---

## 6. 发布与版本（模型与版本）

![模型与版本](ontology-guide/07-models.png)

面板（「模型库」）里每个模型一张卡片：名称、类型、状态（`已发布 / 草稿 / 评审中`）、`有未发布的修改` 标记、当前版本行（`vN · 时间 · 发布人 · N 个数据集正在使用`）。

| 按钮 | 作用 |
|---|---|
| **版本（Versions）** | 版本列表；点某个版本看它与上一版的差异（变更条目 + 变更来源：需求/表达/数据/手工） |
| **发布（Publish）** | 打开发布对话框：本版本声明变更、漂移预览、blockers（阻断）、warnings（可「仍然发布（Publish anyway）」）、发布说明 → 生成新版本 |
| **提交评审（Submit for review）** | 草稿提交评审（状态变 `评审中`） |
| **驳回（Reject）** | 评审状态下驳回 |
| **停用（Retire）** | 已发布模型退役 |
| **编辑该模型（Edit this model）** | 跳回 TBox 编辑器 |
| **N 个数据集正在使用** | 点击看影响面（哪些数据集在用这个模型） |

**关键规则**：编译只读**已发布快照**。只改草稿、只重编译文档都不会变；必须 **发布 → 重新编译**。

---

## 7. 编译：生成 ABox

1. 发布模型（第 6 节）。
2. 打开知识库 → 对文档重新解析/编译。编译器读取**已发布快照**，产出实体行、关系行、拒收关系行。
3. 知识库 → **编译** → 左侧 Artifacts → **本体**：

![数据集本体视图](ontology-guide/09-dataset-ontology.png)

- 顶部统计：`N 个类 · N 条属性 · N 个实体 · N 条关系`、继承边数。
- `编译质量`：`未声明 / 被拒 / 无类 / 缺陷 / 未被使用`。
- 视图 tabs：**类 / 图谱 / 列表 / 关系**。

点 **查看要改什么（Show what to change）** 展开质量总账：

![质量总账](ontology-guide/10-dataset-quality.png)

| 分组 | 含义 | 操作 |
|---|---|---|
| **被拒绝的断言** | 被声明拒绝的关系（声明太窄或非法端点） | 每行是「放宽声明」的编辑，可勾选 |
| **未声明的属性** | 数据里出现、模板没声明的属性 | 每行是「补一条声明」（`补一条声明：<name> —— 观察为 a → b`），可勾选 |
| **未使用的声明** | 模板声明了但数据没用到的类/属性 | 可勾选（收窄或删除声明） |
| 说明 | 「这些行是对**模板**的编辑，编译才会改变数字；只重编译文档不会」 | 勾选后点 **应用并重编译（Apply and re-compile）** |

---

## 8. ABox（实例与断言）

![ABox 类视图](ontology-guide/11-abox-classes.png)

顶栏：

| 控件 | 作用 |
|---|---|
| **数据集下拉**（如 `abox (9)`） | 选择要查看的数据集 |
| **结构漂移（Schema drift，原 Drift）** | 打开/关闭右侧面板 |
| **Review** | 打开/关闭右侧断言审核面板 |
| **类 / 图谱 / 列表 / 关系** | 切换视图 |
| **搜索框** | 在类/实例中过滤 |

视图说明：

- **类（Classes）**：类气泡图，下方是实例数。
- **图谱（Graph）**：实例关系图，显示链接数量。
- **列表（Rows）**：实体断言表（`ENTITIES / CLASS / ALIASES / DESCRIPTION / VALUES / SOURCES`）。
- **关系（Relations）**：关系断言表（`FROM / RELATION / TO / ENDPOINTS / SOURCES`）。

![列表](ontology-guide/12-abox-rows.png)

![关系](ontology-guide/13-abox-relations.png)

### 8.1 结构漂移面板：每个动作做什么

![结构漂移面板](ontology-guide/14-abox-drift.png)

- 未测量时显示「这个数据集还没有对这个模型跑过检测。检测会把已编译的行与声明逐项比对。」
- 点 **运行检测（Run check）**：扫描已编译行，与当前声明比较，写一份测量快照（`ontology_insight`）。

**面板里的行描述的是已发布版本（测量时的快照），不是草稿。** 面板上的动作都**只改模板草稿**，**不会删除 ABox 记录**：

| 动作 | 做什么 | 会不会删 ABox 数据 |
|---|---|---|
| **写入草稿（Write to draft）** | 把「补一条声明 / 放宽声明」写进模板**草稿** | 不会 |
| **删除这条关系（Delete relation）** → 对话框 **从草稿删除（Delete from draft）** | 把这条**声明**从草稿里删掉。对话框原话：*「Only the declaration goes; assertions already in the corpus stay as they are.」* | **不会**；已编译的断言行原样保留，直到重新编译 |
| **删除类（Delete class）** | 从草稿删类；指向它的关系保留另一端，变成缺端点（Issues 会报） | 不会 |
| **忽略并记原因（Dismiss）** | 记录「这个类的漂移我已知悉，原因是…」；只是**显示决定**，不改数据也不改模板 | 不会；可在「已搁置」列表里**恢复** |
| **提交评审（Submit for review）** | 把草稿送评审 | 不会 |

为什么删除声明不会立刻删 ABox：编译是「重新生成」——草稿改了，要**发布新版本 + 重新编译数据集**，ABox 才会按新声明重写。面板顶部的提示就是在说这个：

> Each action writes to the draft. These rows keep describing the published version until it is published and recompiled.

所以「删除这条关系」的含义是：**这条关系声明是多余的（声明了但没有断言），从模型声明里删掉它**；不是删掉已抽取的事实。

### 8.2 Review 面板：待审 / 缺契约字段 / 已判定是什么关系

![Review 面板](ontology-guide/15-abox-review.png)

三个顶部筛选**不是三个互斥状态**，而是三个**查询视图**：

| 视图 | 查什么 | 说明 |
|---|---|---|
| **待审（Awaiting review）** | 还没判定（未接受/未拒绝）的行 | 默认视图：先看没判过的 |
| **缺契约字段（Missing contract fields）** | 缺少 6 个契约字段中**任意一个**的行 | 只对**动作（`action` 类）**有意义（只有动作带契约）；它看的是**整个语料**，不管是否已判定——所以一条已接受的动作也可能出现在这里（例如授权字段还是空的） |
| **已判定（Judged）** | 已经接受或拒绝的行 | 两个判定合在一起；不按人筛选 |

它们的关系：

- 「待审」与「已判定」是**判定状态**（互斥）。
- 「缺契约字段」是**契约完整性**的过滤条件，和判定状态**正交**：一条行可以同时是「待审 + 缺契约字段」，也可以是「已判定 + 缺契约字段」。
- 统计条：`Total / Unreviewed / Accepted / Rejected / Without authorization`——最后一个是动作中 `authorization` 缺失的数量。

6 个契约字段（见 1.6）：`authorization`、`preconditions`、`atomic_effects`、`follow_ups`、`failure_policy`、`audit_required`。

操作：

- 每条断言显示「主语 → 宾语 / 关系名 / 数据集 / 原文引文」，可 **Accept / Reject / Reset**。
- 批量接受时，**契约里写了授权（authorization=present）的行不能被批量接受**——必须逐行读（服务端也会拒）。
- 分页在底部（`Previous / Next`），每页 50 条。

---

## 9. 能力问题（Competency questions）

![能力问题页](ontology-guide/16-questions.png)

顶栏：

| 控件 | 作用 |
|---|---|
| **数据集下拉** | 选择测量用的数据集 |
| **运行检测（Run check）** | 对当前数据集跑一次覆盖度测量（写入测量快照） |
| **新增问题（Add question）** | 新建能力问题 |
| **在画布中打开（Open in canvas）** | 回到 TBox 编辑器 |

左侧是问题列表（每条显示 `答不出 / 部分可答 / 可答` 和 `x/y 个元素`）；右侧是详情。

| 状态 | 含义 |
|---|---|
| `答不出（Cannot answer）` | 必需元素有未满足（覆盖度 0），或问题没有必需元素 |
| `部分可答（Partial）` | 部分必需元素满足（0 < 覆盖度 < 1） |
| `可答（Answerable）` | 全部必需元素满足 |

详情里：

| 按钮/元素 | 作用 |
|---|---|
| **编辑 / 删除（Edit / Delete）** | 编辑/删除该问题 |
| **必需元素（Required elements）** | 每个必需元素一行：`✓` 已满足 / `✗` 必需未满足 / `○` 可选；右侧是观察行数或「已声明，语料无行 / 未声明」 |
| **在画布中定位（Locate <element> in canvas）** | 跳到 TBox 编辑器并定位到该元素（`?focus=`） |
| **跑一次并看证据（Run and show evidence）** | 立即跑一次测量，并在下方显示测量快照（版本 + 时间 + 命中数） |
| **vN · 时间 · x/y 个元素命中** | 这份结果对应的快照 |

新建/编辑对话框：

![新增能力问题](ontology-guide/17-cq-dialog.png)

| 字段/按钮 | 作用 |
|---|---|
| **编号（ID）** | 问题 ID（自动生成，可改） |
| **问题（Question）** | 自然语言问题 |
| **必需元素（Required elements）** | 输入问题时**自动识别**必需元素（`class:Contract \| relation:Contract->Vendor \| property:Contract.amount`，`?` 前缀为可选）；可以手动改 |
| **重新识别（Re-trace from question）** | 手工改过后，重新按问题文本识别 |
| 候选 chips | 列出模型声明的元素（问题命中的排前面），点一下加入/移除，不需要手写语法 |
| **取消 / 保存（Cancel / Save）** | 取消 / 保存 |

规则：

- 必需元素由问题文本自动识别；**空元素不能保存**（覆盖度分母为 0，不可判定）。
- 发布检查：覆盖度 `< 60%` 是 blocker，`< 80%` 是 warning；问题没有必需元素是 warning（`cq_without_elements`）；有声明但没有任何测量快照是 warning（`cq_unmeasured`）。

---

## 10. 动作与审计（Actions / Audit）

![Actions 页](ontology-guide/18-actions.png)

### 10.1 动作是什么（与 Palantir 的区别）

- **动作（Action）** = 模型里 `action` 类的实例（一条普通 ABox 实体行，额外带契约）。它声明「这件事能不能做、谁批准、前提是什么、做了会怎样」，**不是按钮，也不是写回数据的操作**。
- 在对话/检索中，Agent 通过 `get_action_contract` 读契约，通过 `invoke_action`（仅当部署打开执行开关时注入）尝试执行。
- **与 Palantir 的 Action**：Palantir 的 Action 是「对对象数据的写操作」（编辑/创建/关联，写回 Foundry），带权限、校验、审批；RAGFlow 的 Action 是「知识里的动作声明 + 契约 + 外部工具调用」——执行时经 MCP 调外部工具，**不修改 RAGFlow 的数据集/ABox**，只留审计记录。两者共享的思想是：**动作要有契约、门禁、审计**。

### 10.2 契约字段

见 1.6 的表（6 个字段）。每个字段的值来自文档抽取，带原文引文（`q`）；无引文的值视为人工填写。

### 10.3 绑定与 MCP

| 控件 | 作用 |
|---|---|
| **MCP 地址（MCP addresses）** | 每行一个外部工具服务地址（第一行是默认）；每个绑定可选用哪一行或自己填 |
| **保存（Save）** | 保存 MCP 地址 |
| **动作（Actions）** | 动作列表（按 `dataset-wide` / `per document` 分组）；点选后右侧配置绑定（MCP server + tool + 参数映射 + `启用 Enabled` / `只读 Read only` / `允许 Agent 调用 Agent may call it`） |
| **执行记录（Attempts）** | 该动作的执行尝试记录 |
| **补齐旧行（Backfill old rows）** | 给旧动作行补写 `contract_missing_kwd`（幂等，不覆盖已有契约） |

没有动作时显示「该模型没有抽出动作。动作是 `action` 类的实例。」

### 10.4 四道门禁与判定

见 1.6：`allow / confirm / manual / refuse`（取最严格）。常见理由：`unbound`（未绑定）、`binding_disabled`（绑定关）、`tool_unavailable`（工具不在该地址）、`not_qa_callable`（未允许 Agent 调）、`not_read_only`（未标只读）、`exec_disabled`（部署开关关闭）、`authorization_missing`（契约没说谁批准）、`authorization_present`（需要授权 → confirm）、`preconditions_present`（有前置条件 → confirm）。

### 10.5 审计

![审计页](ontology-guide/19-audit.png)

| 控件 | 作用 |
|---|---|
| **All actions / All verdicts / All statuses** | 审计筛选 |
| **上一页 / 1 / N / 下一页** | 分页 |

审计记录**每次尝试，包括被门禁拒绝的**；拒绝理由是模型或绑定的事实依据。

---

## 11. 导出契约（导出）

![导出](ontology-guide/08-export.png)

- **版本（Version）**：选择要导出的版本（默认已发布当前版）。
- **人类可读（Human-readable）**：Markdown 契约（类、关系、属性、继承…）。
- **机器可读（Machine）**：机器可读格式（JSON）。
- **实例（Instances）**：实例数据（JSONL）。

---

## 12. 在检索中使用（Retrieval）

入口：对话 → 设置 → **知识层（Knowledge layer）**。

![知识层](ontology-guide/20-chat-knowledge-layer.png)

| 字段 | 作用 |
|---|---|
| **生效方式（How it applies）** | `跟随模板`（继承 agentic 模板的默认）/ `开启`（本对话强制开启）/ `关闭`（即使模板开启也关闭） |
| **本体模型（Ontology model）** | 选择本体模型（必填；不选则知识层不生效） |
| **模型版本（Model version）** | `跟随已发布版本` 或指定某个版本 |
| **知识库（Knowledge datasets）** | 选择知识层的数据集范围（必填；不选不生效） |
| **超图召回（Hypergraph recall）** | 打开后每次知识检索会额外召回编译好的事实块（hyperedge / hypernode 行），把同一处的一组事实组装进摘要；默认关，增加检索开销；需要文档在超图层产出之后重新编译 |
| **试检索（Try a lookup）** | 用当前表单设置试一次检索：看模型是否真的收窄了检索、引文能否落到文档、超图是否组装出事实块 |

### 12.1 两种运行模式

| 会话文档语料 | 知识层绑定 | 模式 | 行为 |
|---|---|---|---|
| 有 | 完整 | **引导模式（guide）** | 知识层先预取术语 + 断言摘要写进运行指令，模型再去读文档验证；答案必须落回 chunk |
| 无 | 完整 | **直答模式（direct）** | 知识层是唯一答案面，文档检索类工具会被摘掉 |
| 有/无 | 无/不完整 | **关闭（off）** | 与没有这个功能一致 |

注意：知识层**只在 agentic 引擎里生效**。绑定有效时，即使对话的推理级别是普通（naive），这一轮也会走 agentic（有文档语料就是引导模式，没有就是直答模式）；不会再出现「设了开启却静默无效」的情况。

### 12.2 检索范围、版本与超图

- **范围固定**：每次检索只查本模型的编译行（`compilation_template_ids`），`search_ontology`、`traverse_ontology` 和超图读侧都是如此，不会把同一数据集里其它模型的断言混进来。
- **规范行固定**：断言检索只读 **dataset 级合并行**（`scope_kwd=dataset`），不再同时返回文档级行与数据集级行，避免同一断言重复计数；文档级行只用于来源追溯/文档图，超图读文档级事实块（`scope_kwd=doc`）。
- **版本固定**：只查**当前解析到的已发布版本**的编译行（`compilation_template_version_int`）。发布 v2 后，尚未重新编译的文档仍保留 v1 行，它们不会被当作 v2 的证据；重新编译后才恢复命中。
- **审核与失败行**：`review_status_kwd=rejected` 的断言默认硬排除（`skip_unreviewed=true` 时只保留 `accepted`）；schema 违规等编译期未接纳的候选以 `type_kwd=held` 行留档（带 `held_kind_kwd` / `held_reason_kwd`），不参与检索。Action 实体行也不会进入断言检索。
- **证据分级**：`结构性证据（structured）` / `无结构约束（schema_free）` / `无证据（none）`，降级码 `no_model`、`no_match`、`constraint_partial`、`citations_unresolvable`、`coverage_unknown` 随答案回执一起返回。
- **超图**：开启后，摘要里额外包含事实块（根实体、路径/值、覆盖的槽位数、原文块）与覆盖度；没有组装出事实块时回执会写明 `hypergraph_absent` 及原因。

### 12.3 检索时注入的工具

- `search_ontology`：按类/属性/关键词查本体断言行（带引文和 `source_chunk_ids`）。
- `traverse_ontology`：沿声明的关系多跳遍历（hops ≤ 3，校验 domain/range 与继承）。
- `get_action_contract`：读动作契约（避免从沉默推断「不需要批准」）。
- `invoke_action`：仅当部署打开 `RAGFLOW_ONTOLOGY_ACTION_EXEC` 时注入。

### 12.4 排障顺序

1. 模型是否**已发布**（「模型与版本」里状态 `已发布`，不是 `草稿`）。
2. 文档是否在发布后**重新编译**过（数据集 → 编译 → 本体 有没有统计）；如果发布后没重编译，版本过滤会让旧版本行不再命中。
3. 对话设置的「生效方式」是 `开启` 还是 `跟随模板`；模板默认是否开启。
4. 知识层的**模型、版本、知识库范围**是否填全。
5. 用 **试检索** 验证当前设置是否真的能命中；打开超图召回时看是否组装出事实块，没有则看回执里的 `hypergraph_absent` 原因。

---

## 13. 已知限制（不要按这些操作）

- **只改草稿不生效**：编译与测量读已发布快照；必须发布 + 重新编译。
- **画布节点位置不保存**：模板不存坐标，刷新后自动排布。
- **多端点关系不画在画布上**：只在「关系」列表里显示（`not drawn: several endpoints`）。
- **未声明的属性按「属性 × 端点对」计数**：同一个属性名多个端点对会显示多行（如 `related` 多行），补声明时注意。
- **没有 LLM 自动生成能力问题**：问题由人写，元素自动识别。
- **测量是数据集级快照**：删文档不会自动刷新已有测量；重新「运行检测」才会更新。
- **动作绑定要求模型里先有 `action` 类实例**；没有动作时页面为空。
- **Drift 面板的「删除这条关系 / 删除类 / 写入草稿」只改模板草稿**，不会删除已编译的 ABox 行。
- **`via` 是声明式的**：不新增存储列，不改编译器；但必须指向已声明的类，否则阻断发布。
- **检索按已发布版本过滤**：发布新版本后，未重新编译的文档行（旧版本）不会被当前版本的检索命中；重新编译后恢复。
- **超图召回默认关**：需要在对话设置的知识层里打开；超图行由编译产出，文档未重编译时可能提示 `hypergraph_absent`。

---

## 14. 检索使用指导：在对话/搜索结果中使用 ontology

这一节讲怎么把 ontology 用进对话和检索，以及在哪里看到「它真的生效了」。截图均为中文界面（light 主题），示例数据是已发布的 ontology 模型 `ontology`（v1）与知识库 `abox`。

### 14.1 先理解：ontology 检索做什么

- 提问时，系统先把问题交给知识层：用问题里的词匹配 TBox 声明的类/属性，再从 ABox 编译行里检索命中的断言（实体、关系），组成一份**检索摘要**。
- **有文档语料**时是**引导模式（guide）**：摘要只用来提供术语和线索，模型必须回原文验证，答案落回原文 chunk。
- **没有文档语料**时是**直答模式（direct）**：知识层是唯一答案面，文档检索工具会被摘掉。
- 知识层只在 **agentic 引擎**中生效。绑定有效时，即使底部显示 `Naive`，这一轮也会自动走 agentic（有文档语料就是引导模式，没有就是直答模式）。
- 开启知识层后，设置面板的「生效方式」下方会显示「知识层会在 agentic 模式下运行」的提示；输入框上方也会显示「知识层已开启 · 本轮按 agentic 模式运行」。

### 14.2 开启步骤

1. **模型已发布**：Studio → Ontology 模板 → 模型与版本，状态是 `已发布`（不是草稿）。
2. **文档已重新编译**：知识库 → 编译 → 本体，能看到实体/关系统计（发布后必须重编译）。
3. **配置知识层**：打开对话 → 右上角「配置」→ 找到「知识层」：
   - 生效方式选 `开启`；
   - 本体模型选已发布的模型（如 `ontology`）；
   - 模型版本建议 `跟随已发布版本`；
   - 知识库选承载编译行的数据集（如 `abox`，通常不是上面的文档知识库）；
   - 可选：打开「超图召回（事实块）」（默认关，多跳问题更有用）。
4. 点「保存」。
5. 先用「试检索」输入一条问题验证，再在对话里提问。

### 14.3 知识层设置界面

![知识层设置](ontology-guide/21-retrieval-knowledge-layer.png)

| 字段 | 怎么填 / 作用 |
|---|---|
| **生效方式** | `跟随模板` 由智能模板默认值决定；`开启` 本助手覆盖模板；`关闭` 即使模板开启也不生效 |
| **本体模型** | 选择已发布的 Ontology 模型；不选则知识层不生效 |
| **模型版本** | `跟随已发布版本`（推荐）或固定某个已发布版本 |
| **知识库** | 选择编译结果所在的数据集（不是会话里勾选的文档知识库） |
| **超图召回（事实块）** | 打开后每次知识检索额外召回编译好的事实块（hyperedge / hypernode 行），把同一处的一组事实组装进摘要；增加检索开销，需要文档在超图层产出后重新编译 |
| **试检索** | 用当前表单设置直接查一次知识层，不必先保存；验证是否命中、引文是否可读、超图是否组装出事实块 |

### 14.4 试检索：看检索结果和证据

在「试检索」输入 `Which person was born in Dublin?`，点「检索」：

![试检索：结构性证据](ontology-guide/22-retrieval-preview.png)

结果从上到下依次是：

| 元素 | 含义 |
|---|---|
| **证据徽章** `结构性证据` | 结果被声明结构收窄并命中；可以作为模型对本问题的声明来引用 |
| **命中 10 行 / 模型：ontology v1** | 本次命中的断言行数，以及所读的模型版本 |
| **说明文字** | 当前证据等级下这些行可以怎么用 |
| **`applied_filter`（JSON）** | 实际生效的结构过滤（含继承展开）：本例按 `person` 实体或 `born_in` 关系收窄 |
| **引文：可读 N 条 / 不可读 N 条** | 断言的来源 chunk 是否在会话可读文档范围内 |
| **N 行尚未审核** | 命中的断言还没有经过 Review |
| **声明了但没有实例：agent, taxon** | 模型声明了但语料没有实例的类 |
| **覆盖扫描已截断** | coverage 只抽样了 300 行，说明结论来自抽样 |
| **断言列表** | 每行是 `entity`（类 · 名称）或 `relation`（起点 → 终点 (关系)），带「未审核」等标记 |

打开「超图召回（事实块）」后再检索，同一问题会多出事实块区域：

![试检索：超图召回](ontology-guide/23-retrieval-preview-hypergraph.png)

- `事实块：2 个 · 节点覆盖 100%`：召回了两个事实块，节点覆盖度 100%；
- 每个块显示根实体与类（如 `james k. polk (person)`），下面逐行列出 `path: value` 事实；
- `原文块 4 个`：这些事实指向的原始文档块数量。

### 14.5 对话中的展示效果

在对话里提问 `Which person was born in Dublin?`，回答下方会出现知识层回执：

![对话回答与回执摘要](ontology-guide/24-chat-answer-receipt.png)

回执摘要一行显示：`结构性证据`、`携带 10 / 共 10 行`、`模型：ontology v1`、`10 行尚未审核`（有引文不可读时还会显示不可读条数）。

点击回执展开：

![展开知识层回执](ontology-guide/25-chat-receipt-expanded.png)

展开后可以看到：

- 证据等级的使用说明；
- 实际生效的 `applied_filter`（JSON）；
- 每条断言（`entity` / `relation`、类/关系、名称、审核状态）；
- 声明了但没有实例的类。

如果问题没有点名任何已声明的类/属性（例如只写实例名 `James Joyce`），回执会是**无结构约束**，断言只作线索、不能算模型声明：

![无结构约束的回执](ontology-guide/26-chat-receipt-schema-free.png)

### 14.6 证据等级与降级码

| 徽章 | 等级值 | 含义 | 怎么用 |
|---|---|---|---|
| 结构性证据 | `structured` | 被声明结构收窄并命中 | 可以作为模型对本问题的声明来引用 |
| 无结构约束 | `schema_free` | 没有被声明结构收窄（问题没点名声明名、模型读不到或匹配为空） | 只当搜索线索，不能算模型声明 |
| 无证据 | `none` | 没有命中任何断言 | 不要用知识层回答 |

| 降级码 | 含义 | 处理 |
|---|---|---|
| `no_model` | 模型读不到（未发布/不存在/版本读不到） | 确认模型已发布、版本正确 |
| `no_match` | 结构匹配为空，回退为无约束检索 | 看 `applied_filter`；确认问题里的类/属性名 |
| `constraint_partial` | 部分约束匹配为空被丢弃，其余仍收窄 | 看 `applied_filter` 缺了哪一部分 |
| `citations_unresolvable` | 断言的来源 chunk 不在会话可读范围 | 检查知识库/文档权限；或用直答模式 |
| `coverage_unknown` | coverage 采样失败（未知，不是没有） | 稍后重试或检查数据 |
| `hypergraph_absent` | 请求了超图召回但没有组装出事实块 | 看原因：文档未重编译 / 未召回槽位 / 旧编译器行 |

### 14.7 检索范围与版本

- **只查本模型**：`search_ontology`、`traverse_ontology`、超图读侧都按 `compilation_template_ids` 过滤，不会混入同一数据集里其它模型的断言。
- **只查规范 dataset 行**：断言检索/遍历只读 `scope_kwd=dataset` 的合并行，避免同一断言在 doc 行与 dataset 行各返回一次；超图固定读 `scope_kwd=doc` 的事实块/超节点。
- **只查当前解析到的版本**：检索按 `compilation_template_version_int` 过滤；发布 v2 后，未重新编译的文档仍保留 v1 行，不会被 v2 检索命中；重新编译后恢复。
- **拒绝与失败行**：`review_status_kwd=rejected` 的断言默认排除；编译期未接纳的候选写入 `held` 行（schema 违规等，带 `held_kind_kwd`/`held_reason_kwd`），只用于质量诊断，不进入检索。
- **引文可读范围**：会话有文档时按会话文档范围判断；引用解析时会合并绑定知识库的授权数据集，因此断言指向知识库 chunk 时也能落到 `reference`；只有可读 chunk 才会获得 `[ID:n]` 引用句柄。直答模式（无文档）回退到绑定知识库的可读数据集。
- **未审核断言默认携带**：回执会标注「未审核」，API 可用 `skip_unreviewed` 过滤（只保留 `accepted`）；`rejected` 无论如何不返回。
- **超图召回默认关**：打开后才会召回事实块；文档未在超图层产出之后重新编译时，可能提示 `hypergraph_absent`。

### 14.8 检索时注入的工具

| 工具 | 作用 |
|---|---|
| `search_ontology` | 按类/属性/关键词查本体断言行（带引文与来源 chunk） |
| `traverse_ontology` | 沿声明的关系多跳遍历（hops ≤ 3，校验 domain/range 与继承） |
| `get_action_contract` | 读动作契约（避免从沉默推断「不需要批准」） |
| `invoke_action` | 仅当部署打开 `RAGFLOW_ONTOLOGY_ACTION_EXEC` 时注入 |

对话里展开「思考过程 · 调用工具 N 次」可以看到模型是否调用了 `search_ontology`、`traverse_ontology` 等工具。

### 14.9 如何证明生效

按顺序检查：

1. **试检索**里 `evidence_level` 是 `结构性证据`（或预期的 `无结构约束`/`无证据`），且 `applied_filter` 有内容（结构性证据时）；
2. 对话回答下方出现**知识层回执**（证据徽章、携带 x/y 行、模型版本）；
3. 展开回执能看到**断言列表**（`entity` / `relation`）和 `applied_filter`；
4. 需要多跳/明确调用时，在「思考过程」里能看到 `search_ontology` / `traverse_ontology` 的调用记录；
5. 打开超图召回时，试检索/回执里出现**事实块**（数量、节点覆盖、块内 `path: value`、原文块数量）。

### 14.10 常见问题

| 现象 | 可能原因 | 处理 |
|---|---|---|
| 回答下方没有回执 | 知识层未开启/未保存；模型或知识库没选全；用的是旧会话配置 | 配置 → 知识层重新选择并保存；重新提问 |
| 试检索显示「无结构约束」 | 问题里没有出现声明的类/属性名（只写了实例名）；或模型未发布/读不到 | 问题里带上声明词汇（如 `person`、`born_in`）；给类/属性补别名或中文 label |
| 「声明了但没有实例」 | 语料没有抽到该类 | 检查编译结果；补规则/描述后重新发布并重编译 |
| 「引文不可读」 | 来源文档不在当前对话可读范围 | 检查知识库/文档权限；或改用直答模式（不挂文档） |
| 「覆盖扫描已截断」 | coverage 只抽样 300 行 | 结论来自抽样，不代表全集 |
| 超图没有事实块 | 文档未重编译 / 问题没有召回槽位 / 旧编译器行 | 重新编译文档；看回执里的 `hypergraph_absent` 原因 |
