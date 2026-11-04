# Design Document

## Overview

一句话：**mvp-identity-trust 是一条身份信任链把 user / community / collab 三个各自独立的服务串成一个事务——user 用 Ed25519 私钥签 JWT，公钥经环境变量注入下游，community / collab 本地验签取 `sub` 认身份、不回调；本顶层 design 只画这条链的跨 service 全景与事务级一致性约束，三个 service 的内部设计以三份已审 design 为准、引用不重写。**

这份 design 是**组织层**，不是重新设计。它要回答的唯一问题是：三份各自成立、各自已审的 service design，作为**一个事务一次放行**时，接缝处必须共同成立的东西是什么？答案收敛成五类事务级视图：身份信任链全景、身份契约的权威定义、三 service 边界与依赖方向、事务级架构硬门、以及一条跨 service 端到端信任链的正确性属性。三个 service 各自的分层、接口、数据模型、错误处理、逐 service Correctness Properties **不在本文重述**——它们在各自 design 内、已审通过、本文引用其路径为准。

本文的全部事务级约束与三份 service design 并无冲突（三份已天然同构、天然对齐同一份契约与同一组锁版本）；本文做的是把「本就一致」显式抬成事务级单一真相，使任何一份 service design 日后若漂移，都能以本文为准裁回。

## Architecture

本节是事务级架构视图——身份信任链全景。结论先行：三个 service **只经身份契约（JWT + 验签公钥）单向耦合，不共享任何代码、不共享任何库、运行期零回调**。user 是链的唯一源头（签），community / collab 是链的两个消费端（只验），信任沿公钥单向流动。

```mermaid
graph LR
    Agent["agent / 端调用方"]

    subgraph USER["user 服务（身份源头 / 签发者）"]
        direction TB
        UF["MCP_Facade<br/>streamable HTTP"]
        UC["Account_Core<br/>注册/登录/信息/JWT 签发"]
        UDB[("user_db<br/>独占")]
        UF --> UC --> UDB
    end

    subgraph COMM["community 服务（验签消费端）"]
        direction TB
        CF["MCP_Facade<br/>streamable HTTP"]
        CC["Work_Core<br/>本地验签取 sub"]
        CDB[("community_db<br/>独占")]
        CF --> CC --> CDB
    end

    subgraph COLL["collab 服务（验签消费端）"]
        direction TB
        LF["MCP_Facade<br/>streamable HTTP"]
        LC["Sync_Core<br/>本地验签取 sub"]
        LDB[("collab_db<br/>独占")]
        LF --> LC --> LDB
    end

    PK["验签公钥（EdDSA/Ed25519）<br/>user 公布"]

    Agent -->|MCP over HTTP| UF
    Agent -->|带 JWT，MCP over HTTP| CF
    Agent -->|带 JWT，MCP over HTTP| LF

    UC -->|Ed25519 私钥签 JWT（sub=user_id）| PK
    PK -.环境变量注入.-> CC
    PK -.环境变量注入.-> LC

    CC -. 不回调 .-x UC
    LC -. 不回调 .-x UC
```

全景要点（每一点都是事务级硬约束，各 service design 内已各自落地）：

- **三 service 同构而独立**：每个都是「streamable HTTP MCP 门面（壳薄）→ 领域核（核重）→ 独占 PG 库」三层，门面只编排不判定，核不感知传输、不感知 pgx。三份 design 分别落在 Account_Core / Work_Core / Sync_Core。
- **耦合面只有一条，且单向**：user 的 Ed25519 私钥签 JWT → 公钥经环境变量注入 community / collab → 下游本地验签取 `sub` 认 user_id。除这条身份契约外，三 service 之间**没有任何编译期依赖、没有任何运行期调用**（图中 `--x` 标注的「不回调」）。
- **公钥是信任的唯一载体**：公钥 user 公布、环境变量注入下游，不入库、不进仓库；下游持公钥即可零往返认身份，user 宕机不影响下游用已注入公钥验签有效 JWT。
- **每个 service 对外一律 MCP**：三个门面都是 streamable HTTP MCP，能力一律以 MCP tool 暴露，agent 可直接接入任一 service。

## 身份契约的权威定义（事务级单一真相）

结论先行：**下面这张表是整个事务里身份契约的唯一真相源。三份 service design 的 JWT 契约全部指向这里——user design 的「JWT 契约」节、community design 的「与 requirements 的一处对齐」节、collab design 的同名节，描述的都是这一份契约，本文把它抬成事务级定义，任何分歧以本表为准。**

唯一真源的文件权威是 `docs/spec/mvp-identity-trust/design.md` 的本节及其契约表。三份 service design 可以解释本 service 如何消费契约，但不得改写算法、`sub` 语义、密钥注入方式或不回调约束；任何契约变更必须先改本表并重新报审，而不是在单个 service 内局部漂移。

| 契约项 | 事务级权威值 | 谁用 | 对应 Req |
|---|---|---|---|
| 签名算法 | `EdDSA` | user 签 / community、collab 验 | Req 1.1, 1.3, 1.4 |
| 密钥体制 | Ed25519（非对称；私钥签、公钥验） | 私钥仅 user、公钥下发下游 | Req 1.1, 2.1 |
| user_id 承载声明 | `sub` | user 写入 / 下游读取 | Req 1.2, 1.3, 1.4 |
| 验签公钥分发 | user 公布 → **环境变量注入**下游（PEM）；不入库、不进仓库 | community、collab 启动期加载，缺失 fail fast | Req 2.1, 2.2, 2.4 |
| 签名私钥分发 | **环境变量注入** user（PEM）；不入库、不进仓库 | 仅 user 进程持有 | Req 2.3 |
| 验签是否回调 user | **否**——下游仅凭本地公钥 + 契约验签，运行期零 user 依赖 | community、collab | Req 1.5 |

为什么是这几项锁死（第一性，三份 design 已各自论证，本文只收口）：

- **选 EdDSA/Ed25519 而非 RS256/HS\***：曲线与参数固定、无 padding/位数陷阱；公钥 32 字节、验签快（下游每请求都要验，速度即吞吐）；非对称天然匹配「私钥只在 user、公钥对外公布」的无状态模型——HS\* 对称会迫使把签名密钥分发给下游，违背「私钥只在 user」。（详见 user design「签名算法决策」。）
- **选 `sub` 承载 user_id**：令牌主体就是账号，`sub`（subject）是 JWT 标准语义，下游取 `sub` 即得 user_id，不自造私有声明。
- **公钥走环境变量注入而非运行期拉取**：user design 公布了 `account.verification_contract` tool，但下游 MVP **不在运行期调它拉公钥**——以环境变量静态注入最简、零运行期耦合、无 user 可用性依赖；公钥轮转时下游重启注入新值。这是三份 design 共同的收敛，本文确认为事务级口径。

## Components and Interfaces

本节是事务级组件视图——三 service 的边界与依赖方向。结论先行：**三 service 各自独占一个 Go module、一个领域核包、一个 PG 库、一组对外 MCP tool；彼此的依赖方向只有「下游 ← 身份契约 ← user」一条单向边，没有任何一条指向对方代码或库。** 各 service 内部的组件与接口（门面/核/Repository 分层、方法签名）以各自 design 为准，顶层不展开，下表只做事务级边界索引。

| 维度 | user（签发者） | community（验签消费端） | collab（验签消费端） |
|---|---|---|---|
| Go module | `github.com/xt-line/maker-kit/maker-cloud/services/user` | `.../services/community` | `.../services/collab` |
| 领域核包 | `account`（Account_Core） | `work`（Work_Core） | `syncobj`（Sync_Core，避开标准库 `sync`） |
| 独占库 | user_db | community_db | collab_db |
| 对外 MCP tool | `account.register` / `account.login` / `account.get_profile` / `account.update_profile` / `account.verification_contract` | `work.publish` / `work.list` / `work.get` / `work.delete` | `sync.push` / `sync.pull` / `sync.list` |
| 身份角色 | 既签发又自验（`TokenSigner` 含 `Sign`+`Verify`） | 只验签（`TokenVerifier` 仅 `Verify`） | 只验签（`TokenVerifier` 仅 `Verify`） |
| tool 集合权威出处 | user design「MCP_Facade」节 | community design「MCP_Facade」节 | collab design「MCP_Facade」节 |

依赖方向的事务级硬约束（本文不展开各 service 内部的三层依赖，那在各自 design 内）：

- **service 间唯一允许的依赖**：community / collab 依赖的是 user 公布的「验签公钥 + 身份契约」这份**数据契约**，不是 user 的**代码**。这条依赖在编译期不可见（下游不 import user 任何包）、在运行期不发生调用（下游不回调 user）。
- **三库彼此不可见**：user_db / community_db / collab_db 各由其服务独占，任一服务的连接配置只指向自己的库（各 service design 的冒烟测试已各自验「无另两库连接」）。
- **tool 集合不在顶层展开**：每个 service 的对外能力、入参、委派关系以各自 design 为准，本文只列 tool 名做边界索引，不重述其语义。

## Data Models

本节是事务级数据视图。顶层**不重述**三 service 各自库的表结构（accounts / works / sync_objects 分别在各自 design 内，已审为准）；事务级唯一跨 service 的数据契约是**流经信任链的 JWT**——它是三 service 间唯一共享的数据形状，也是本事务要锁死的接缝数据模型。

### 跨 service 数据契约：JWT Claims（事务级权威形状）

user 签发、community / collab 读取的 JWT，其 Claims 形状三方必须一致（以 user design 的 Claims 为权威，本文抬为事务级定义）：

```jsonc
{
  "sub": "<user_id>",        // user_id 承载字段——下游一律从 sub 取（Req 1.2, 1.3）
  "iss": "maker-cloud/user", // 签发者标识
  "iat": 1710000000,         // 签发时刻
  "exp": 1710003600          // 过期时刻（MVP 基线 1h，可配）
}
```

- **`sub` 是跨 service 的唯一身份字段**：user 写入、community / collab 读取，三方对「user_id 在哪」零分歧（Req 1.4）。
- **公钥不是 JWT 的一部分，是带外分发的数据**：验签公钥（PEM）经环境变量注入下游，与 JWT 分离，不随 token 传输（Req 2.2, 2.4）。
- **token 不落任一下游库**：community / collab 验签取 `sub` 后即用，JWT 本身不持久化；user_id（取自 `sub`）才作为归属写入下游库（community 的 `publisher_user_id`、collab 的 `owner_user_id`），均按不透明 TEXT 存，不解释其内部结构。

### 三库的数据归属（事务级边界，不重述表结构）

| 库 | 独占服务 | user_id 在库中的落点 | 表结构权威出处 |
|---|---|---|---|
| user_db | user | `accounts.user_id`（UUID 主键，签发源） | user design「Data Models」 |
| community_db | community | `works.publisher_user_id`（TEXT，取自 JWT `sub`，发布时写定不可变） | community design「Data Models」 |
| collab_db | collab | `sync_objects.owner_user_id`（TEXT，取自 JWT `sub`，创建时写定不可变） | collab design「Data Models」 |

事务级不变量：user_id 由 user 在 `accounts` 签发（UUID）、经 JWT `sub` 流向下游、在下游库作为归属写定后不可变。三库各自独占，互不持有对方的表、互不跨库查询。

## 事务级架构硬门

这三道硬门是「三份 service design 作为一个事务放行」时必须共同成立、且**跨 service 才能校验**的约束。各 service design 已各自在其范围内落地，本文把它们抬成事务级门禁，统一校验口径。

### 硬门一：编译期零依赖（三库独占 + 核互不 import + 不共享库）

- 任一 service 的领域核**不得 import 另两 service 的任何代码**（Req 3.3）。
- 三 service **不共享领域库**——身份信任链仅经身份契约耦合，不经共享代码或共享库耦合（Req 3.4）。
- 三库独占，任一 service 不访问另两 service 的数据库（Req 3.1, 3.2）。
- 校验方式：每个 service 用 `go list -deps` / `go/packages` 解析 import 图，并写成随 `go test` 自动执行的静态门；断言领域核不 import 另两 service 的模块、MCP SDK 或 pgx，且三 service 不共享领域库。三库独占另由各 service 的连接配置静态断言与冒烟测试共同覆盖；事务级验收时三份须同时为绿。

### 硬门二：全系选型统一且精确 pin

三 service 的核心依赖**版本号逐项对齐、一律精确 pin（`=x.y.z`，不开 caret）**（Req 4）。这是「本就一致」——三份 design 的依赖清单已逐行相同，本文抬为事务级单一锁版本表：

| 依赖 | 事务级锁定版本 | 三 service 一致性 | 对应 Req |
|---|---|---|---|
| Go toolchain | 1.27.3 | 全一致 | Req 4.1 |
| `github.com/jackc/pgx/v5` | v5.7.2 | 全一致（PG 驱动 + pgxpool） | Req 4.2 |
| `github.com/modelcontextprotocol/go-sdk` | v1.8.0 | 全一致（与 team-service / iot-cloud / build-service 全系一致） | Req 4.3 |
| `pgregory.net/rapid` | v1.3.0 | 全一致（属性测试，仅测试依赖） | Req 4.4 |

> 说明：各 service design 的依赖清单另含 `golang-jwt/jwt/v5` v5.3.1、`golang.org/x/crypto` v0.31.0、`google/uuid` v1.6.0；user 额外用 `golang.org/x/crypto/argon2`（community / collab 不列密码哈希库）。这些是 service 范围内的选型，版本亦已对齐，以各自 design 的依赖清单为准，本文不重列——本门只锁 Req 4 点名的四项全系统一依赖。`golang-jwt/jwt/v5` 取 v5.3.1 是因为 `go-sdk v1.8.0` 直接要求该版本，MVS 会选择它；不以 `replace` 强制降版。

### 硬门三：对外一律 MCP

三 service 各自对外提供 streamable HTTP MCP 门面，每项对外能力以 MCP tool 形态暴露，对外不先开私有 REST；门面壳薄只做协议编排与委派、不承载业务判定（Req 5.1, 5.2, 5.3）。各 service design 的「MCP_Facade」节与「门面委派保真」属性已各自守护本门。

## 收编说明

本顶层 design **引用**以下三份已审 service design，不复制、不覆盖、不推翻其内容。三份各自负责的设计范围与权威路径如下（路径相对 maker-cloud 根 `maker-kit/maker-cloud/`）：

| service | 已审 design 路径 | 该 design 负责的设计范围（顶层不重述） |
|---|---|---|
| user | `services/user/docs/spec/mvp-account/design.md` | Account 领域核三层分层、5 个基础 MCP tool + dev-only 公开用户列表、accounts 表数据模型、argon2id 密码哈希决策、EdDSA JWT 契约与 Claims 结构、错误集、14 条 Correctness Properties、测试策略、依赖清单 |
| community | `services/community/docs/spec/mvp-gallery/design.md` | Work 领域核三层分层、4 个 MCP tool 接口、works 表数据模型、删除归属校验、本地验签（只验不签）、错误集、13 条 Correctness Properties、测试策略、依赖清单 |
| collab | `services/collab/docs/spec/mvp-sync/design.md` | Sync_Object 领域核三层分层、3 个 MCP tool 接口、sync_objects 表数据模型、版本 CAS 乐观并发裁决、数据隔离、本地验签（只验不签）、错误集、12 条 Correctness Properties、测试策略、依赖清单 |

收编原则：

- 三份 service design 各自定义自己服务的**分层、接口、数据模型、Correctness Properties、测试策略、依赖清单**；本顶层 design **一概不重述**——要看某 service 内部如何实现，直接读其 design。
- 顶层只补三份**单独未覆盖、但作为一个事务必须成立**的接缝与一致性：身份契约的事务级权威定义、跨 service 依赖方向与硬门、跨 service 端到端信任链属性。
- 凡顶层事务级约束与某份 service design 的局部写法冲突，以顶层并上报架构裁决为准（本次三份已天然对齐，无实际冲突）。

## Correctness Properties

*一条属性是在系统所有合法执行中都应成立的特征或行为——是对「系统应当做什么」的形式化陈述。属性把人读的规格和机器可验的正确性保证连接起来。*

本节**只列跨 service 的事务级属性**，不复制任何一份 service design 的逐 service 属性（user 14 条、community 13 条、collab 12 条，各在其 design 内已审、各自以 rapid 属性测试守护，顶层不重列）。顶层唯一要新增守护的，是三份单独都证不到、只有把三者当一个事务端到端贯通才能证的那一条——身份信任链是否真的闭合。

该属性的性质决定它是一个**跨 service 集成验证点**（end-to-end integration），而非单 service 的内存 PBT：它要验的是「user 真实签发的 JWT，被 community / collab 用 user 真实公布的公钥真实验签、真实取回 user_id」这条贯穿三进程的链路，落点在事务级集成测试，不落在任一 service 的核内存属性里（那些已由各自 design 覆盖）。

### Property 1: 身份信任链端到端闭合

*For any* user 为任一 user_id 签发的有效 JWT，community 与 collab 各自用 user 公布、经环境变量注入的同一把 Ed25519 验签公钥，按身份契约（`EdDSA`、user_id 承载于 `sub`）本地验签，都应验签通过并取出与签入该 JWT **完全相同**的 user_id；且整个验签过程不向 user 发起任何回调。

**Validates: Requirements 1.1, 1.2, 1.3, 1.4, 1.5, 2.2, 2.4**

（即顶层 Req 1 身份契约跨三服务一致，并间接守护 Req 2 公钥环境变量注入与 Req 1.5 下游不回调。）

> 落点：本属性作为**事务级集成验证点**实现——用 user 的 TokenSigner 以真实私钥签 JWT，分别交给 community 的 TokenVerifier 与 collab 的 TokenVerifier（各自以环境变量注入的对应公钥构造）本地验签，断言两侧取出的 `sub` 均等于签入值、且验签路径不含任何对 user 的网络调用。它复核的是三份 service design 的 JWT 契约在接缝处真对齐，而非替代任何一份 service 内部已有的验签属性（user 的 Property 14「验签契约自洽往返」、community/collab 的 Property 2「验签取值正确」各自在 service 范围内已验）。

## Error Handling

事务级错误处理只有一条跨 service 口径：**身份契约不匹配必须表现为「验签失败」，而非静默放行或各 service 分叉解读**。

- 下游任一 service 若用不匹配的公钥 / 算法 / 声明字段验签，一律落到该 service 的 `ErrInvalidToken`（各 service design 已定义），对外统一为「登录状态无效」，不泄露失败细分。
- user 不可用时，community / collab 仍用已注入公钥完成本地验签，不回调 user，也不把 user 的不可用误报为自身故障。有效 JWT 对应的作品与同步操作照常执行；注册、登录、资料更新等必须由 user 承接的操作在 user 侧失败。下游不得因此跳过验签、弱化算法或回退到任何共享密钥。
- 公钥 / 私钥缺失（环境变量未注入）、公网未配 TLS，三 service 一律启动期 fail fast（各 service design 的「fail fast 于启动」已各自落地），不运行到一半才暴露接缝断裂。
- 各 service 内部的错误集（user 的 `ErrInvalidCredentials` 等、community 的 `ErrForbidden`/`ErrWorkNotFound` 等、collab 的 `ErrVersionConflict`/`ErrNotAccessible` 等）属各自范围，以各自 design 为准，顶层不重述。

## Testing Strategy

事务级测试策略只定**跨 service 收口标准**，不重述三份 service design 各自的属性/示例/集成/冒烟测试计划（那些在各自 design 内）。

### 事务级收口标准（Req 6）

整份作为一个事务**一次放行、整份实现**，不切碎为多个阶段门禁分别放行（Req 6.5）。放行时以下须同时为真：

- **每个 service 的核 Correctness Properties 以 rapid 运行不少于 100 次迭代并真实跑全绿**（Req 6.1）——user 14 条、community 13 条、collab 12 条，各自 design 已规定 rapid v1.3.0、单 property 单测试、≥100 迭代、带 `Feature: {name}, Property {n}` 标签。
- **每个 service 的 pgx 持久化层针对真实 PostgreSQL 运行集成测试**（Req 6.2）；若验证环境无 docker 起 PG，则对应 pgx 集成测试**如实标记为待验证**，且核 PBT 仍须真实跑全绿（Req 6.3）。
- **三 service 各自 `go build` 与 `go test` 全绿**（Req 6.4）。
- **事务级 Property 1（身份信任链端到端闭合）作为跨 service 集成验证点跑过**——这是顶层相对三份 service 新增的唯一测试项，验证三者接缝真对齐。

### PBT 适用性（事务级）

- **逐 service 核**：PBT 适用，已由各自 design 以 rapid 覆盖，顶层不重复。
- **事务级身份信任链**：本质是三进程端到端的集成验证（Property 1），**以集成测试落地**而非顶层另起内存 PBT——跨 service 的信任闭合要的是「真签真验真取值」，1 条贯通链路即给出高价值保证，用 100 次随机 user_id 的签发/验签循环增强覆盖即可，不涉及外部高成本依赖时可就地多迭代。
- **事务级架构硬门**（编译期零依赖、锁版本一致、对外一律 MCP）：以**静态检查 / 构建检查**落地（import 图检查、`go.mod` 版本断言、tool 列表断言），非属性测试——它们是结构约束，不是「对所有输入成立」的行为属性。

## 事务级收编边界重申

- **collab 与 iot-kit 边界**：collab 同步的是归属某 user_id 的用户态数据（工程、设置），不碰设备协议、不与设备通信——设备通信归 iot-kit。此为事务级重申，详见 requirements 与 collab design，顶层不展开。
- **后置项**：三 service 各自的后置项（user 的 OAuth/MFA、community 的互动/对象存储、collab 的实时推送/CRDT 等）均不在本事务范围，引入任一项须先满足对应 service spec 的翻盘条件并重开 spec。
