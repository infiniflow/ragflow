---
sidebar_position: 90
title: Desktop Local Folder Zero-Copy Source
sidebar_label: Desktop Local Folder Source
slug: /design/desktop_local_fs_zero_copy
---

# 桌面版本地目录零拷贝接入：需求与设计

- Status: draft
- Scope: `ragflow-desktop`（`desktop` build tag）；共享代码同时为 server 版的外部存储零拷贝铺路
- Companion: [UI 交互稿](./desktop-local-fs-ui.html)

## 1. 目标与非目标

### 1.1 目标

| 编号 | 目标 |
| --- | --- |
| G1 | 本地目录可以被一个或多个 dataset 索引，**源文件不复制**、不搬迁、不重命名 |
| G2 | 目录/文件改名 **不触发重新解析**，已建索引与 chunks 全部保留 |
| G3 | 源目录及其子目录体系在 **文件（File）页可见**，可逐级浏览 |
| G4 | 应用频繁关闭的情况下，关闭期间的变化能在启动后正确收敛 |
| G5 | macOS / Linux / Windows 三平台行为一致，差异只出现在系统接口层 |
| G6 | 与 server 版共享同一套代码；对现有 dataset 的行为**零影响** |
| G7 | 抽象可直接复用于 server 版的外部存储（S3/WebDAV 等）零拷贝 source |

### 1.2 非目标

- **不写回源目录**：任何 RAGFlow 操作都不重命名、不删除、不修改用户的文件。
- **不支持多主机共享同一本地路径**：`filesystem` source 只在"解析进程拥有该磁盘"时开放，能力由运行期开关门控（桌面默认开，server 默认关）。
- **不做路径级绑定**：不支持"子目录 A → dataset X，子目录 B → dataset Y"，绑定粒度是整个源；需要拆分时注册第二个源。
- **不依赖持久文件系统事件日志**（FSEvents event id / USN journal）作为正确性来源。
- **v1 不做流式解析**：大文件仍整读入内存，配大小上限；`Open` 接口按流式定义，后续可换。

## 2. 需求（可验收）

### R1 身份稳定：改名不重解析

- 文档身份 `docID` 只由 `(kb, connector, 稳定源身份)` 决定，与路径无关。
- 稳定源身份：unix = `dev:ino`；Windows = `volumeSerial:fileIndex`。
- 验收：把 `notes/2024/` 改名为 `notes/archive/`，扫描后所有 `document.id`、`chunk`、向量不变，`progress/解析状态`不回退，`parse` 任务数为 0。
- 验收：整个 root 目录被移动到另一个绝对路径（内容不变），修改 source 配置里的 root 后扫描，解析任务数仍为 0。
- 验收：文件内容变化 → 该文件重新解析，其他文件不动。

### R2 既有 dataset 零影响

- 新增列全部可空；`import_mode` 默认 `copy`；现有文档的 `location`/读取路径/`docID` 完全不变。
- 验收：升级后不注册任何本地目录，跑现有 unit/integration 套件行为不变；已有 connector 绑定的 dataset 不产生额外解析。

### R3 零拷贝映射到 dataset

- 创建 dataset 时可指定一个本地文件夹（桌面特有），二者 1 对 1 绑定；每个文件在该 dataset 内是一篇 `document`（独立 chunks/向量），磁盘仍只有一份。
- 验收：对象存储（desktop 下 `<data>/s3-objects`）里**不存在**该源文件的 key；删除 dataset 只删索引与树，不删磁盘文件。

### R4 文件页可见目录体系

- 镜像子树挂在既有 `.knowledgebase/<dataset>` 文件夹下，按真实目录结构呈现子目录与文件（不新增顶层节点、不新增页面）。
- 文件行的"所属知识库"列显示所有引用它的 dataset。
- 验收：源下三层目录在文件页可逐级进入；文件行徽章数量 = 绑定数。

### R5 关闭后收敛

- 启动即核对；运行期事件只降低延迟；定时兜底。
- 验收：关闭应用 → 删除若干文件、改名若干目录、修改若干文件内容 → 启动后一次核对收敛到正确状态（删除的行消失、改名不重解析、修改的重解析）。

### R6 安全与降级

- 源不可达（外置盘拔出/权限丢失）时不删除任何索引，只标记状态。
- 卷被替换（同路径不同卷）时不得把旧索引当新内容，必须显式确认后重建。
- 路径逃逸、symlink 出逃、大小写冲突、长路径、被占用文件均有明确处理。

## 3. 现状事实（设计的出发点）

| 事实 | 位置 |
| --- | --- |
| 复制只发生在 sink 的 `Put` | `internal/service/document/sync_document.go:129` |
| connector 已能懒取字节（`FetchRef`/`Fetcher`） | `internal/syncer/connector/models.go:33-50`、`internal/syncer/sync_runner.go:453-464` |
| 扫描期判重不读字节 | `internal/syncer/sync_runner.go:449`、`internal/service/sync_document_id_resolver.go:105` |
| 剪枝先收齐快照再删 | `internal/syncer/prune_runner.go:71-95` |
| 任务按 `(connector, kb)` 成对创建与串行化 | `internal/dao/sync_task.go:60-65`、`:224-231` |
| 桌面启动会回收被 kill 的 running 任务 | `internal/dao/sync_task.go:533` |
| 绑定表 `connector2kb` | `internal/entity/connector.go:131-140`、`internal/dao/connector.go:126` |
| 文件树是 `file` 表 + `parent_id`，dataset 内容由 `InitDatasetDocs` 投影 | `internal/entity/file.go:20-32`、`internal/dao/file.go:532-640` |
| 该投影每次列根目录都会把文档行**改挂回** dataset 文件夹 | `internal/dao/file.go:646-652` |
| 文件页已有"一个文件多个 dataset"的徽章列 | `internal/service/file/file_folder.go:157`、`web/src/pages/files/files-table.tsx:260` |
| 读取面只有两个解析器、五个调用点 | `internal/ingestion/component/document_storage.go:48,75`、`internal/service/document/document_crud.go:24` |
| `document.location` 是"我们存储里的 key" | `internal/entity/document.go:39` |
| `document.source_type` 已是 `"<source>/<connectorID>"` | `internal/service/sync_task_service.go:110` |
| 手动 link 到 dataset 会复制 `file.location` | `internal/service/document/file2document.go:251-253` |

## 4. 概念模型

```
创建 dataset（可选：指定本地文件夹 ← 桌面特有）
  └── connector(source=filesystem, root=该文件夹)  ──  ① 1:1，创建时绑定
        └── 文件树（file 行，挂在既有 .knowledgebase/<dataset>/ 下，镜像真实目录）
              └── 文件行（file，location=NULL，source_identity=inode，source_locator=相对路径）
                    │ ② file2document（每个文件一条）
                    ▼
              document（kb_id = 该 dataset；source_type = "filesystem/<cid>"；读时走 connector）
                    │ ③ connector.Read(source_locator)
                    ▼
                  源字节（不落地）
```

- **创建时绑定**：`connector2kb` 记录 1:1 关系，一个文件夹只属于一个 dataset（理由见 §10）。
- **树属于 dataset**（挂在既有 dataset 文件夹下），所以 dataset 页是平铺列表、文件页才有层级——沿用现有分工，不引入新视图。
- 上传的文档不受影响：它仍写 `location`，与本地文件的 `source_locator` 在同一 dataset 内共存（§9.4）。

## 5. 数据模型

### 5.1 新增字段

```sql
-- 文档：源侧地址与廉价变更令牌
ALTER TABLE document ADD COLUMN source_locator  TEXT NULL;
ALTER TABLE document ADD COLUMN source_revision VARCHAR(64) NULL;

-- 文件行：稳定身份（扫描时据此匹配行）与当前路径
ALTER TABLE file ADD COLUMN source_identity VARCHAR(96) NULL;
ALTER TABLE file ADD COLUMN source_locator  TEXT NULL;

-- 绑定：导入模式（copy = 现状；reference = 零拷贝）
ALTER TABLE connector2kb ADD COLUMN import_mode VARCHAR(16) NOT NULL DEFAULT 'copy';

-- 源：所在卷的标识，用于识别"同路径换了盘"
ALTER TABLE connector ADD COLUMN root_identity VARCHAR(128) NOT NULL DEFAULT '';
```

语义：

- `source_locator` 为 **NULL** 表示"RAGFlow 持有副本"，即今天的一切行为。三处既有的清理路径都用 `location == nil` 表示"没有可删的对象"（`internal/service/document/document_crud.go:717`、`internal/service/user_delete.go:268`、`internal/service/dataset/crud.go:561`），因此零拷贝文档天然安全。
- `source_revision` 为 NULL 表示"该文档沿用旧的单级判重（`content_hash` vs `Fingerprint`）"，保证**存量 connector 绑定零行为变化**。
- `source_identity` 格式 `v1:<dev>:<ino>`（unix）/ `v1:<volumeSerial>:<fileIndex>`（Windows）。
- `root_identity` 格式 `v1:<fsid>`；仅 `filesystem` 源使用，首次扫描写入。

### 5.2 不变的字段

`document.id`、`document.kb_id`、`document.location`、`document.content_hash`、`document.source_type` 的既有语义全部保留。

### 5.3 迁移

- 纯加列，无回填，无数据改写；`import_mode` 默认 `copy`，`root_identity` 默认空。
- 同步更新 `docs/administrator/upgrade_and_migration/database_change_log.md`。
- 唯一一次性的副作用：新注册的 filesystem 源第一次扫描会为每个文件读一遍内容算 `content_hash`（随后即可用 revision 跳过）。存量数据不参与，因此不构成"既有 dataset 受影响"。

### 5.4 字段调整的必要性与合理性

总原则：**只加可空列，不改既有列的语义，不做回填**。每个新增字段都必须回答"不加它会失去什么"，而不是"加上更方便"。

| 字段 | 必须新增的理由 | 复用现有结构的代价 |
| --- | --- | --- |
| `document.source_locator` | 需要一个"我们没有副本"的**可空表示**。`NULL` 已经被三条既有清理路径当作"没有对象可删"（`document_crud.go:717`、`user_delete.go:268`、`dataset/crud.go:561`），因此零拷贝文档在删除/注销/删库时天然安全，无需改那三段代码 | 把路径塞进 `location`：该列是 `size:255;index`（`entity/document.go:39`），S3 对象 key 会超长被截断；预览/缩略图 key 推导把它当 storage key；删除路径必须靠字符串前缀嗅探区分"这是路径还是 key"，这正是被否掉的字符串协议 |
| `document.source_revision` | 扫描期**不读字节**就要判断"变没变"。`content_hash` 必须是真内容摘要——它对外暴露在 chunk 元数据（`chunk.go:1179`）和版本变更记录（`document_dataset_update.go:843`） | 复用 `content_hash` 存 mtime/ETag：既有 S3 connector 已经这么干了（`sync_document.go:77-80` 存的是 ETag），字段语义已被污染；继续沿用则永远无法区分"touch 一下"和"内容真变了"，零拷贝下每次 touch 都要重新解析 |
| `file.source_identity` | 镜像**目录行没有 docID**（docID 只属于 document），改名后必须还能认出同一行。文件的身份虽然隐含在 docID 里，但扫描是先比对"磁盘条目 ↔ file 行"再决定要不要碰 document | 按 `(parent_id, name)` 匹配：目录改名 = 新增一棵子树 + 删除一棵子树，文件页会闪断、文件夹 id 全部换新；空目录与"刚删掉的目录"无法区分，剪枝语义随之变复杂 |
| `file.source_locator` | 目录改名对账时可直接改一行；数据集页"所在目录"列需要它 | 每次从 `parent_id` 链递归求路径（每个文件 N 次查询）或干脆不显示层级——两者都让"目录体系可见"这个需求打折 |
| `connector2kb.import_mode` | 模式是**绑定**的属性而不是源的属性。桌面版虽是 1 对 1，但这一列让"同一份配置在 server 版多对多绑定"保持同一条代码路径，也避免把桌面特有的概念写进 connector | 放 connector：源本身没有"导入模式"，它是导入方（dataset）的选择，语义错位；放 dataset：一个库只能全引用或全复制，无法与 server 版共用同一实现 |
| `connector.root_identity` | 检测"同一路径换了盘"。没有它，把另一块盘挂到同一路径后，旧索引会被静默指向新磁盘（相同 `dev` 号复用会撞身份） | 放 `connector.config`：config 是用户可编辑的表单数据，保存时整体覆盖（`dao/connector.go:126-175`），运行期状态会被抹掉或被人为改写；放内存：重启即丢 |

**为什么不是一张新表**：层级已经是 `file` + `parent_id` 的既定模型（`entity/file.go:20-32`），身份与路径是既有行的属性。新建 `source_file` 表会重复 `file` 的语义，并且每次文件页列表都要 join 一次。

**为什么不是一个 JSON 列**（比如 `document.source_ref`）：`source_locator` 要参与改名对账的比较、`source_revision` 要参与 SQL 层的判重；塞进 JSON 后两者都变成应用层解析，索引与查询都无法使用，而且迁移与排查成本更高。

**类型与索引**：`source_locator` / `source_identity` 用 `TEXT`，因为长度无上界且**从不进 WHERE**（查询仍走 `id` / `parent_id` / `kb_id`），所以不建索引；`source_revision` 固定 64 字符；全部可空，存量行保持 NULL，从而"是否零拷贝"由 `source_locator IS NULL` 一句话判定。

**迁移安全性**：MySQL 8 的加列是 instant DDL；桌面版 SQLite 的 `ADD COLUMN` 是 O(1)。没有回填、没有索引重建、没有数据改写，升级窗口内老代码继续可用（新列被忽略）。

**最小集合与可裁剪顺序**：6 个字段里，`document.source_locator`、`document.source_revision`、`connector2kb.import_mode` 是功能必需；`file.source_identity` 决定"目录改名是否重解析"，必需；`file.source_locator` 与 `connector.root_identity` 属于"退化体验/安全防护"，如果第一版要再压，可以最后砍这两个，代价分别是"目录列每次递归求路径"和"换盘需要用户手动重建"。

## 6. 身份与改名（R1 的核心）

### 6.1 为什么必须换身份

`docID = Hash128(kbID + ":" + connectorID + ":" + sourceID)`（`internal/service/sync_document_id_resolver.go:66-67`）。只要 `sourceID` 是路径，改名 = 换身份 = 删 + 建 + 重新解析，这是数学结论。

### 6.2 方案

- connector 的 `SourceID` = 稳定身份（inode / file ID）。`docID` 因此对路径免疫。
- 路径是**可变属性**：`source_locator`。
- 扫描时逐条对比 `(stored_revision, stored_locator)` 与 `(revision, locator)`：

| revision | locator | 动作 |
| --- | --- | --- |
| 相同 | 相同 | skip，不读字节 |
| 相同 | 不同 | **移动**：只更新 `name`、`source_locator`、`file.parent_id`；不 Fetch、不解析 |
| 不同 | 任意 | 读字节 → 算 `content_hash`：相同则只更新 revision+locator；不同则走正常更新并重新解析 |

- 目录行（`file.type='folder'`）按 `source_identity` 匹配：改名 = 一次 UPDATE（`name` + `parent_id`）；子项的 `parent_id` 是 folder 的 UUID，不变；子文档只改 `source_locator` 前缀。**一棵子树改名 = N 次 UPDATE + 0 次解析。**

### 6.3 降级

拿不到稳定身份时（网络盘、某些 FUSE 挂载、容器卷）：

- `SourceID` 退回相对路径，改名 = 删除 + 新增 = 重解析。
- UI 在该源上显示"此位置不支持稳定身份，改名将触发重新解析"，不静默降级。

### 6.4 卷替换保护

- `root_identity` 与当前卷的 `fsid` 不一致 → 源进入 `replaced` 状态：**暂停扫描与剪枝**，UI 提示"该路径上的磁盘已更换，需要确认重建索引"。
- 用户确认后才删除旧索引并全量重建；绝不静默把旧索引指向新盘。

### 6.5 既有 dataset 不受影响

- 换身份只作用于 `source=filesystem` 的新源；`sourceID` 语义由 connector 自己决定，`docID` 公式不变。
- 存量文档的 `source_locator`/`source_revision` 为 NULL → 走旧分支，路径与索引不动。

## 7. 字节读取路径（G6/G7 的关键）

### 7.1 收敛

新建叶子包 `internal/blobs`（不 import service/ingestion/syncer）：

```go
type Kind int // Object | Locator

type Ref struct {
    Kind Kind
    Bucket, Key string     // Kind == Object
    SourceType, Locator string // Kind == Locator
}

// Opener 由 source 族实现；filesystem 不需要凭据，S3/WebDAV 从 connector 配置取。
type Opener interface {
    Open(ctx context.Context, locator string) (io.ReadCloser, int64, error)
}

func Resolve(ctx context.Context, db *gorm.DB, doc *entity.Document) (Ref, error)
func Fetch(ctx context.Context, ref Ref) ([]byte, error) // 内部 ReadAll + 大小上限
```

- 把现在**两份重复**的解析器合并成一个：`component.ResolveDocumentStorage`（`document_storage.go:75-110`）与 `DocumentService.GetDocumentStorageAddress`（`document_crud.go:24-55`）逻辑逐行相同。
- `FetchBinary(ctx, bucket, path)` → `Fetch(ctx, ref)`；调用点 5 处：`parser.go:687`、`chunker/pdfcrop_cgo.go:65`、`vision_enhancement_cgo.go:291`、`document_artifact.go:345`、`document_crud.go:71`；另有 `document_parse.go:151` 的存在性预检（对 Locator 改为 `stat`）。
- 依赖方向：`ingestion → blobs ← connector`，connector 不反向依赖 ingestion/service。

### 7.2 非零拷贝路径必须逐字节等价

`Kind == Object` 分支的行为与今天完全相同（同一个 `storage.Get`），回归测试覆盖：上传文档的解析、预览、下载、PDF 裁图。

## 8. 同步与变更捕获（R5）

### 8.1 三层，一套实现

| 机制 | 角色 | 说明 |
| --- | --- | --- |
| 启动核对 | **主机制** | 应用启动后对每个源跑一次全量 stat 扫描 + 剪枝；关闭期间的变化都在这里收敛 |
| fsnotify | 延迟优化 | 事件静默 3s 后把源标脏，触发同一套扫描；溢出/`MustScanSubDirs`/唤醒/重挂载 → 全量 |
| 周期扫描 | 兜底 | 复用 `RefreshFreq`，默认 15 分钟 |

watcher 与定时器**只做**"标脏 + 去抖触发"；`scan(source)` 幂等、可中断、可串行。事件丢失不会导致永久不一致。

### 8.2 成本模型

- stat-only ≈ 1–2 µs/文件（热缓存）：10 万文件 0.2–1 秒。
- **必须逐文件 stat**：目录 mtime 只反映增删改名，原地写文件不改父目录 mtime。
- 只有 revision 变了才读内容（第 6.2 节的两级判断）。
- 大目录：首批 200 条先提交（现有 batch 机制），其余后台；UI 显示"已核对 x/y"。
- 启动限速，避免一侧风扇起飞。

### 8.3 关闭/异常边界

| 场景 | 处理 |
| --- | --- |
| 关在扫描中途 | `SyncTaskDAO.RecoverRunning`（`internal/dao/sync_task.go:533`）在下次启动把 running 任务重新排期；checkpoint 续跑 |
| 外置盘未挂载 | 源 `unreachable`：跳过扫描与剪枝，索引不动，UI 提示 |
| 目录不可读/枚举中断 | 扫描任务失败（`NextBatch` 返回 error），`PruneRunner` 因未收齐快照而不删除 |
| 文件正在被写 | 读前后各 stat 一次，revision 变化则本轮跳过并稍后重试 |
| 源路径被改（root 换了位置） | locator 是相对路径，身份不变 → 0 变化；只更新 `connector.config.root` |
| 换成另一个目录 | 身份全不相同，视为"重建来源"；需用户确认，不能静默剪枝 |

## 9. File 树投影（R4）

### 9.1 形态：镜像子树挂在既有 dataset 文件夹下

```
我的文件
├── skills                            (既有，租户级)
└── .knowledgebase                    (既有，共享)
      └── 团队笔记                     (既有 dataset 文件夹)
            ├── 2024/                  ← 镜像目录（file.type=folder, source_identity=inode）
            │     └── report.pdf
            ├── todo.md
            └── 产品白皮书.pdf          ← 之后上传的文档（location 有值，挂在 dataset 根）
```

- **不新增租户级"本地文件夹"节点**：镜像树就长在该 dataset 原本的文件夹里，保持现有视图与导航习惯。
- 上传的文档仍然挂在 dataset 文件夹根（`addFileFromKB` 的既有行为），两类来源在文件页因此一眼可辨：一个在镜像子树里，一个在根上。
- 子目录就是 `file` 行（`type='folder'`），导航按 `parent_id` + 面包屑，深度不限。

### 9.2 必须同时改的两处

1. **`InitDatasetDocs` 保留镜像行的父目录**（`internal/dao/file.go:532-640`）：现在每次列根目录都会把文档行**改挂回** dataset 文件夹（`:646-652`），树会被拍平。改动只针对 `source_locator IS NOT NULL` 的行；上传/复制文档（`source_locator` 为 NULL）行为一字不变，满足 R2。
2. **`addFileFromKB`/`newAFileFromKB` 的 `Location`**：现在写空串指针（`document_upload.go:272`、`internal/dao/file.go:716`），镜像行应为 `NULL`（`removeFileObject` 的 guard 在 `internal/service/file/file_delete.go:88`，因此删除时不会碰磁盘）。

### 9.3 只读交互

文件页对镜像子树禁用写操作（重命名/移动/删除）：改了 DB 下次扫描就还原，改磁盘更不允许。动作替换为：**在访达/Finder 中显示**、**立即核对**、**移除索引**。视觉上角标区分。

权限：镜像目录行的 `user_id` 与同目录下上传文档的 file 行一致（即 dataset 所有者，`addFileFromKB` 的既有写法），因此沿用 `getByPfID` 的现有过滤规则（`internal/dao/file.go:86`），不引入第二套权限口径。

### 9.4 同一 dataset 中两类文档共存

创建时指定了本地目录，之后仍然可以上传文档；两者在同一个 dataset 里并存，互不干扰：

| | 本地文件 | 上传文档 |
| --- | --- | --- |
| `document.location` | `NULL` | 有值（`kb.ID` 桶里的 key） |
| `document.source_locator` | 相对路径 | `NULL` |
| `document.source_type` | `filesystem/<cid>` | `local` |
| 字节来源 | connector 读盘 | 对象存储 |
| 文件页位置 | `.knowledgebase/<dataset>/<镜像子树>` | `.knowledgebase/<dataset>/`（根） |
| 删除时 | 只删索引 | 删索引 + 删 blob |
| 被 PRUNE 影响 | 是（按 `source_type` 隔离） | **否** |

- 读路径按 `source_locator` 是否为 NULL 分派（`blobs.Resolve`），dataset 上不需要任何"是否本地源"的开关。
- 同名不冲突：上传走 `UniqueFileName`（`document_upload.go:58-63`，`NameExistsInKB` 全库查重），同名会自动变成 `xx (1).pdf`，不会覆盖本地文件；扫描也从不写回磁盘，所以不存在反向覆盖。
- PRUNE 只删 `(kb_id, source_type="filesystem/<cid>")` 的文档（`sync_prune_service.go:49-62`），上传文档的 `source_type='local'` 不在其中。
- 删除 dataset：两类文档的索引都删；上传文档额外删对象存储里的 blob；本地文件不删磁盘。
- 唯一的界面成本：dataset 文档表需要"来源"列区分两类，并给本地文件加"所在目录"列（列表是平铺的，见 §13.3）。

## 10. 绑定与生命周期

| 操作 | 动作 |
| --- | --- |
| 创建 dataset 时指定本地文件夹 | 建 connector + `connector2kb(import_mode, 1:1)`；首次核对后为该库回填全部 document + f2d（幂等） |
| 解绑 | 删该库 `source_type = "filesystem/<cid>"` 的 document + f2d；不动 file 行，不动磁盘 |
| 删除 dataset | 同上 + 删 `connector2kb` 与 connector；树随 dataset 文件夹一起消失；不删磁盘 |
| 删除源（仅删索引） | 删所有相关 document + f2d + 镜像 file 行；不删磁盘 |
| 手动 link 单个文件到另一个库 | 允许，文件行徽章多一个；document 必须**复制 `source_type` 与 `source_locator`**（见 10.1） |

**桌面版采用 1:1**：一个本地文件夹只属于一个 dataset，创建时绑定，之后不允许把同一目录再绑到第二个 dataset（UI 提示"该文件夹已被 <dataset> 使用"）。三个理由：

- 视图不重复：镜像树长在 `.knowledgebase/<dataset>` 下，一源两库会出现两棵一模一样的树；
- 身份不重复：`docID` 含 `kbID`，一源两库必然两套 chunks/向量（两份解析成本），而用户完全没有收益；
- 映射可解释：dataset 与目录一一对应，"删 dataset = 删这棵树 + 索引，目录还在"。

真要共享，可后续放开并明确接受"两棵树 + 两遍解析"；`connector2kb` 本身是多对多表，放开只是去掉一条校验。

**root 不允许重叠**（新 root 不能是已注册 root 的祖先或后代），否则同一物理文件会出现在两个 dataset 的树里，被两遍解析。

运行时：一条 `(connector, kb)` 一条 task（`internal/dao/sync_task.go:60-65`）；1:1 下就是一条 task 对应一个 dataset。指纹与剪枝都按 `(kb, source_type)` 隔离（`sync_runner.go:111`、`sync_prune_service.go:49`），因此**上传的文档永远不会被剪枝碰到**。

### 10.1 必须修的既有缺陷

`convertFiles` 创建文档时不设 `source_type`（默认 `local`）且直接 `doc.Location = file.Location`（`internal/service/document/file2document.go:251-253`）；镜像文件的 `location` 是 NULL，于是新文档读写皆不可用（`document_storage.go:104` 报 "document location is empty"）。修法：链接镜像文件时把 `file.source_type`/`file.source_locator` 复制到 document。

## 11. 平台适配（R5/G5）

| | macOS | Linux | Windows |
| --- | --- | --- | --- |
| 目录选择 | `NSOpenPanel`（TCC 授权必需，禁止手输路径） | 文件对话框 / 手输允许 | `IFileOpenDialog` |
| 稳定身份 | `dev:ino` | `dev:ino` | volume serial + file index（`GetFileInformationByHandle`） |
| 变更通知 | FSEvents（recursive 原生） | inotify（需逐目录 watch；注意 `max_user_watches`） | `ReadDirectoryChangesW`（recursive） |
| 事件不可靠时 | `MustScanSubDirs` → 全量 | queue overflow → 全量 | buffer overflow → 全量 |
| 路径 | 大小写保留、Unicode NFD 归一化比较 | 大小写敏感 | 大小写不敏感、`\\?\` 长路径、保留名（`CON`…） |
| 文件占用 | 一般可读 | 一般可读 | 被 Word/Excel 占用时 sharing violation → 重试 |
| 卷标识 | `statfs` fsid | `statfs` fsid | `GetVolumeInformation` serial |

统一规则：路径在 DB 中一律用 `/` 分隔的相对路径；写入/读取时再本地化。

## 12. 接口

绑定是创建时的 1:1，所以源的操作都挂在 dataset 下，不另开一套资源：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/v1/capabilities` | `{ local_fs_source: bool, native_picker: bool }`，前端据此显隐"本地文件系统"选项 |
| POST | `/api/v1/datasets` | 既有接口加可选 `source`：`{type:"filesystem", path, recursive, ignore[], scan_interval, import_mode}`；一个事务里建 dataset + connector + 绑定，随后触发首次核对 |
| GET | `/api/v1/datasets/:id/source` | 源状态：`state`(ok/unreachable/replaced/scanning)、`path`、`last_scan_at`、`file_count`、`stable_identity` |
| POST | `/api/v1/datasets/:id/source/scan` | 立即核对（幂等触发） |
| PUT | `/api/v1/datasets/:id/source` | 改 root / ignore / 核对间隔；root 变更需要显式确认（等于重建索引） |
| DELETE | `/api/v1/datasets/:id/source` | 解除绑定：删该 dataset 的本地文件索引与镜像树，不删磁盘文件 |
| POST | `/api/v1/datasets/:id/source/reveal` | 桌面壳专用：返回一次性令牌，由壳执行"在访达中显示" |
| GET | `/api/v1/files?parent_id=` | 既有接口不变，镜像树浏览复用它 |

## 13. UI 交互（详见 HTML 稿）

### 13.1 不新增视图，数据源页面保持原样

- 数据源页面仍是既有的「用户设置 → 数据源」，桌面版**一条也不裁剪**（connector 实现本来就共享、无 build tag，桌面二进制已链接全部实现）。不为本地文件夹单开新页面，也不在侧栏新增入口。
- `filesystem` 只是这批 source 里多出来的一个，并且只出现在**创建数据集**的对话框里（桌面特有）；能力由 `GET /api/v1/capabilities.local_fs_source` 控制显隐，开关关闭时对话框与 server 版逐像素一致。

### 13.2 创建数据集时指定本地文件系统（桌面特有）

创建对话框保持原样，只加第三个选项：

```
名称 / 嵌入模型 / 解析器
数据来源（桌面版多一项）
  ( ) 标准            → 创建后由「上传文件」填充，行为与 server 版完全一致
  (•) 本地文件系统     → [选择文件夹…]（仅桌面版）
```

- 选「本地文件系统」时才出现目录选择器与三个次要项（导入模式默认为引用、核对频率、忽略规则）。
- **创建时不做"从网络上传"**：上传是创建之后的行为，不变。
- 名称默认取目录名；创建后立刻执行一次核对，界面只显示"正在核对…"。

### 13.3 数据集页面：平铺列表 + 来源列 + 所在目录列

dataset 的文档列表来自 `document` 表按 `kb_id` 平铺（`dao/document.go:122-138`，无 parent 维度），**没有子目录**。因此：

- 创建时指定了本地目录 → 首次核对后列表里就是该目录下所有可索引文件，一行一个，扁平；
- 之后上传的文档混在同一张表里，靠"来源"列区分（`本地文件` / `本地上传`）；
- 给本地文件加"所在目录"列（取 `source_locator` 的目录部分），让平铺列表不丢层级信息；
- 表头上方放来源条：`📁 ~/Documents/notes · 引用模式（不复制）· 上次核对 2 分钟前 · [立即核对]`。

**不改 dataset 列表的模型**：给 `DocumentListOptions` 加 parent 维度 + 前端树形浏览是另一件事，会与"保持原视图"冲突，不做。

### 13.4 文件页面：镜像子树在 dataset 文件夹下

- `.knowledgebase / 团队笔记 / …` 展开为真实目录树，深度不限；文件行显示所属知识库徽章；镜像节点带只读角标。
- 上传的文档出现在同一 dataset 文件夹的根上，两类来源一眼可辨。
- 顶部状态条覆盖 `核对中 / 源不可达 / 磁盘已更换`，每种都说明"索引是否被改动"。

### 13.5 来源设置（从来源条进入的抽屉）

位置、模式、上次核对、稳定身份、忽略规则、核对策略、危险操作（移除索引，明确"不删磁盘文件"）。绑定关系在 1:1 下只读展示，不提供"再绑定一个数据集"的入口。

### 13.6 文案

创建对话框固定一句："文件留在原处，不会复制；删除数据集或文档不会删除你的文件。"

## 14. 失败模式与降级

| 失败 | 表现 | 处置 |
| --- | --- | --- |
| 源不可达 | 源 `unreachable` | 不扫描、不剪枝；文件页 banner；恢复后自动补扫 |
| 枚举中断 | SYNC/PRUNE 失败 | 保持现状；任务日志给出首个失败路径 |
| 卷替换 | 源 `replaced` | 暂停；要求用户确认重建 |
| 无稳定身份 | 源带 `degraded` 标记 | 改名 = 重解析；UI 提前说明 |
| 文件过大 | 解析失败（大小上限） | 标记跳过，不影响其他文件 |
| 读取时文件被改写 | revision 前后不一致 | 本轮跳过，下轮重试；不产生半截内容 |
| 权限被撤 | 该文件读取失败 | 任务失败并提示，不删索引 |

## 15. 测试计划

unit（无外部服务，`bash build.sh --test`）：

- 身份：`inode` 稳定；改名只产生 UPDATE；内容变化触发重解析。
- 树投影：`InitDatasetDocs` 不移动镜像行；镜像行 `location` 为 NULL；`kbs_info` 徽章数 = 绑定数。
- 绑定：一源两库 → 2 份 document、1 份 file 行、解绑互不影响。
- 剪枝：枚举失败时不删除；不可达时不删除。
- 读取：`blobs.Fetch` 对 Object 分支行为与旧实现逐字节一致。

`desktop` 构建内的集成测试（`t.TempDir()`）：

- 全链路：注册目录 → 扫描 → 解析 → 预览 → 下载 → 删除索引；断言源文件 mtime 与内容不变，`<data>/s3-objects` 无对应 key。
- 关闭模拟：扫描中途取消 → 重新启动 → 收敛。
- 目录改名：子树改名后解析任务数为 0。

## 16. 交付顺序

1. `internal/blobs` + 合并两个解析器（对 server 等价重构，可独立评审）。
2. 加列迁移 + `database_change_log.md`。
3. sink 的 reference 分支（不 Put、`location=NULL`、CAS 改到 `source_locator`——`sync_document.go:300-308` 的 `location = NULL` 在 SQL 三值逻辑下永不匹配，必须改）。
4. `filesystem` connector：copy 模式先跑通（复用既有路径），再开 reference。
5. 文件树投影改造（`InitDatasetDocs` 保留镜像父目录、镜像子树建在 dataset 文件夹下、只读交互）。
6. 变更捕获（启动核对 / fsnotify / 周期）+ 平台适配。
7. 桌面 UI（见 HTML 稿）+ 能力位接口。

## 17. 开放问题

- `import_mode=copy` 与 `reference` 是否都要在桌面暴露？当前建议只露 reference，copy 留给"高级"。
- 大文件流式解析（> 上限）是否进入 v1？
- 桌面版 1:1 的约束以后要不要放开（放开后一个文件夹会有两棵镜像树、两遍解析）？
- 源树的空目录在剪枝后是否自动移除（建议保留，避免用户困惑）。

## 18. 实现状态（2026-12-10）

### 已落地

| 部分 | 位置 |
|---|---|
| 能力位（桌面 true / server false） | `internal/capability/capability_{desktop,default}.go`；`GET /api/v1/capabilities` |
| 新增列（可空，无回填） | `document.source_locator/source_revision`、`file.source_identity/source_locator`、`connector.root_identity/source_state`、`connector2kb.import_mode` |
| 读取缝合并为一条 | `internal/blobs`（`Resolve`/`FetchLimited`/`Opener` 注册表）；`component.ResolveDocumentStorage` 与 `DocumentService.ResolveDocumentBlob` 共用，`FetchRef` 分派对象/源 |
| sink 的 reference 分支 | 不 Put、`location=NULL`、写 `source_locator`/`source_revision`；CAS 改到 `source_locator` |
| 改名不重解析 | `syncDocumentUnchanged`/`syncDocumentMoved`：revision 相同、locator 不同 → 只更新地址；文件树行同步移到新目录（`FileDAO.MoveMirrorFile`） |
| 桌面 connector | `connector/filesystem_desktop.go` + `filesystem_identity_{unix,windows}.go`；`builtin_{desktop,default}.go` 控制注册 |
| 卷标识 | `internal/localfs`（unix `statfs` fsid / Windows 卷序列号）；`FilesystemConnector.checkVolume` 在扫描、剪枝、读取、手动扫描前比对，不一致即拒绝 |
| 文件树镜像 | `dao/file.go`：`addFileFromKB` 保留镜像父目录、`ensureMirrorFolders` 建目录行、`MoveMirrorFile` 处理改名 |
| 关闭期间收敛 | `syncer/source_watch_desktop.go`：启动补偿扫描（无在途任务时排一次 sync）、fsnotify 3s 去抖、15 分钟兜底、不可达标记 `source_state` |
| 手动 link 到其他库 | `convertFiles` 对镜像文件复制 `source_type`/`source_locator`，不再写 NULL `location` |
| 大文件 | 每个源 `max_document_bytes`（默认 128 MiB），读取期拒绝并带明确信息；`blobs.MaxFetchBytes` 仍为全局硬上限 |
| 桌面 API | `POST/GET/DELETE /api/v1/datasets/:dataset_id/local-source`、`POST .../scan` |
| 前端入口 | `useCapabilities()` 按能力位显隐创建对话框中的「本地文件夹」；创建后调用 attach 接口；原生目录选择走 `window.ragflowDesktop.pickFolder` |

验证：`go build ./...`、`go build -tags desktop ./internal/... ./cmd/...`、两种 tag 的 `go vet` 均通过；
`internal/blobs`、`internal/syncer/...`、`internal/dao`、`internal/service/document` 全绿；
新增用例覆盖改名身份稳定、reference 不写对象、rename 只更新地址、不可读目录剪枝失败、路径逃逸拒绝、卷标识/上限。

### 已知边界（不是遗留 TODO）

1. **Windows 身份**：`os.FileInfo` 不携带文件 id，`source_identity` 退化为路径，改名会被当作删除+新增（UI 需在源设置里说明）；unix 上是 `dev:ino`。
2. **流式解析**：parser 接口仍是 `[]byte`，大文件靠 `max_document_bytes` 拒绝而不是流式处理。
3. **跨平台事件**：Linux 的 inotify 需要逐目录 watch，事件队列溢出时降级为全量扫描（已按此实现）；不依赖任何平台的持久事件日志。
