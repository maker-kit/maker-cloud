# Requirements Document

## Introduction

mvp-identity-trust 是一个覆盖 maker-cloud 三服务（user / community / collab）的**单一事务入口**。它不重新设计三服务——三份 service spec 已审核通过、内容为准；本顶层 spec 只做「事务级组织 + 跨 service 一致性收口」，引用三份已审 spec 的逐 service 需求 / 设计 / 任务，补齐三份单独未覆盖、但作为一个事务必须成立的跨 service 约束，不复制、不覆盖、不推翻。

这个事务的核心是一条**身份信任链**：user 作为身份源头，用 Ed25519 私钥签发 JWT（EdDSA 签名、user_id 写入 `sub` 声明）；community 与 collab 作为验签消费端，用 user 公布的验签公钥在本地验签、从 `sub` 取 user_id 认定身份，**不回调 user 服务**。三服务各自独占数据库、编译期零依赖、各自对外以 streamable HTTP MCP 门面暴露能力。整份作为一个事务**一次放行、一口气实现**——不切碎成多个小阶段门禁。

本顶层 spec 由 requirements.md、design.md、tasks.md 三份共同构成；三份已同步收口，作为一个事务整体报审。

三服务的角色与边界各一句话：

- **user = 身份源头 / 签发者**：注册、登录、账号信息，是 community / collab 的 user_id 唯一签发者；对外暴露 streamable HTTP MCP 门面。
- **community = 作品社区 / 验签消费端**：案例库 / 作品分享，本地验签 user 的 JWT 认定操作者身份，不回调 user；对外暴露 streamable HTTP MCP 门面。
- **collab = 多端数据同步 / 验签消费端**：用户态数据（工程、设置）多端同步，本地验签 user 的 JWT 认定请求者身份，不回调 user；对外暴露 streamable HTTP MCP 门面。

## Glossary

- **身份信任链 (Identity_Trust_Chain)**: 由 user 签发、community / collab 本地验签构成的单向信任链路。user 是唯一签发点，下游只验不签、不回调。
- **Transaction_Scope**: 本事务覆盖的三服务整体（user + community + collab）及其三份已审 service spec。
- **Signing_Service**: 身份信任链的签发端，即 user 服务。
- **Verifying_Service**: 身份信任链的验签消费端，即 community 服务与 collab 服务。
- **身份契约 (Identity_Contract)**: 跨三服务统一的 JWT 约定，含签名算法、user_id 声明字段与验签公钥分发方式，是三服务间的接缝契约。
- **JWT**: user 服务登录成功后签发的无状态会话凭证，内含 user_id 及签发 / 过期声明，由 user 私钥签名。
- **EdDSA / Ed25519**: 本事务统一的 JWT 签名算法（EdDSA）与其密钥体制（Ed25519 曲线）。user 以 Ed25519 私钥签名，下游以对应公钥验签。
- **sub 声明**: JWT 中承载 user_id 的标准声明字段。三服务一致约定 user_id 写于 `sub`，下游一律从 `sub` 提取 user_id。
- **验签公钥 (Verification_Public_Key)**: user 公布、供 community / collab 本地验签 JWT 的 Ed25519 公钥。经环境变量注入下游，不入库、不进仓库。
- **三库独占 (Per_Service_Database)**: user_db / community_db / collab_db 各由其服务独占，任一服务不访问另两服务的数据库。
- **编译期零依赖 (Compile_Time_Independence)**: 任一服务的领域核不得 import 另两服务的代码、不得与另两服务共享库。
- **核 Correctness Properties**: 每个服务 design 中列出的领域核正确性性质，以 rapid 属性测试表达。
- **rapid**: 本事务统一采用的 Go 属性测试库（pgregory.net/rapid）。
- **iot-kit**: maker-kit 中负责设备协议与设备通信的能力。collab 不碰设备协议；将来的实时推送可复用其传输层，但不并入 iot-kit。
- **三份已审 service spec**: user 的 mvp-account、community 的 mvp-gallery、collab 的 mvp-sync 三份 spec，内容已审核通过，本事务引用为准、不改写。

## 三份 service spec 的收编

本事务**引用**以下三份已审 service spec 的逐 service 需求 / 设计 / 任务，顶层不复制其逐条 EARS，只在本文档补事务级一致性约束。三份内容已审核通过，为准、不改写、不覆盖、不推翻：

- **user（身份源头 / 签发者）**: `services/user/docs/spec/mvp-account/`（requirements.md + design.md + tasks.md）
- **community（验签消费端）**: `services/community/docs/spec/mvp-gallery/`（requirements.md + design.md + tasks.md）
- **collab（验签消费端）**: `services/collab/docs/spec/mvp-sync/`（requirements.md + design.md + tasks.md）

（路径相对 maker-cloud 根 `maker-kit/maker-cloud/`。）

收编原则：三份 service spec 各自定义自己服务的领域核、MCP 门面、持久化与逐条验收标准；本顶层 spec 不再重述这些，只约束「三份作为一个事务放行时必须共同成立」的接缝与选型一致性。凡本文档的事务级约束与三份 service spec 的局部写法冲突，以本文档并上报架构裁决为准。

## Requirements

### Requirement 1: 身份契约跨三服务一致

**User Story:** 作为 maker-cloud 架构，我想让 user 签发与 community / collab 验签遵循同一份身份契约，这样身份信任链在三服务间严丝合缝、不因各服务理解分叉而断链。

#### Acceptance Criteria

1. THE Signing_Service SHALL 以 EdDSA 签名算法、使用 Ed25519 私钥签发 JWT。
2. THE Signing_Service SHALL 将 user_id 写入 JWT 的 `sub` 声明。
3. WHEN 任一 Verifying_Service 验证一枚 JWT, THE Verifying_Service SHALL 以 EdDSA 算法用 Ed25519 验签公钥校验签名，并从 `sub` 声明提取 user_id。
4. THE Transaction_Scope SHALL 在 user 与 community、user 与 collab 之间统一身份契约的签名算法（EdDSA / Ed25519）与 user_id 声明字段（`sub`）。
5. WHILE 任一 Verifying_Service 验签 JWT, THE 验证过程 SHALL 仅依赖 user 公布的验签公钥与身份契约，不回调 Signing_Service。
6. WHILE Signing_Service 不可用, THE Verifying_Service SHALL 继续使用启动时经环境变量注入的验签公钥独立验签，有效 JWT 对应的下游受保护操作 SHALL 照常执行。
7. IF Signing_Service 不可用, THEN THE Transaction_Scope SHALL 使依赖 Signing_Service 的注册、登录与资料更新操作返回 Signing_Service 不可用，且 Verifying_Service SHALL NOT 将这种情况误报为自身故障，亦 SHALL NOT 回退到弱验签或跳过验签。

### Requirement 2: 验签公钥分发方式一致

**User Story:** 作为运维者，我想三服务以同一种方式分发与注入验签公钥，这样密钥的来源与边界在事务内统一、不入库、不进仓库。

#### Acceptance Criteria

1. THE Signing_Service SHALL 公布供下游本地验签的 Ed25519 验签公钥。
2. WHERE community 或 collab 需要验签公钥, THE Verifying_Service SHALL 经环境变量注入验签公钥，不从自身数据库或仓库读取验签公钥。
3. THE Signing_Service SHALL 经环境变量注入 Ed25519 签名私钥，不入库、不进仓库。
4. THE Transaction_Scope SHALL 使三服务共享同一验签公钥分发约定（user 公布、环境变量注入下游）。

### Requirement 3: 三库独占且编译期零依赖

**User Story:** 作为 maker-cloud 架构，我想三服务各自独占数据库且编译期互不依赖，这样三服务可独立演进、独立部署，不因共享库而相互牵连。

#### Acceptance Criteria

1. THE user 服务 SHALL 独占 user_db，THE community 服务 SHALL 独占 community_db，THE collab 服务 SHALL 独占 collab_db。
2. THE Transaction_Scope SHALL 保证任一服务不访问另两服务的数据库。
3. THE Transaction_Scope SHALL 保证任一服务的领域核不 import 另两服务的代码。
4. THE Transaction_Scope SHALL 保证三服务不共享领域库，身份信任链仅经身份契约（JWT + 验签公钥）耦合，不经共享代码或共享库耦合。

### Requirement 4: 全系选型统一且精确锁版本

**User Story:** 作为依赖管理者，我想三服务采用统一且精确锁定的技术选型，这样全事务构建可复现、不因版本漂移而行为分叉。

#### Acceptance Criteria

1. THE Transaction_Scope SHALL 使三服务统一采用 Go 1.27.3。
2. THE Transaction_Scope SHALL 使三服务统一采用 PostgreSQL，并以 jackc/pgx v5.7.2 作为数据库驱动。
3. THE Transaction_Scope SHALL 使三服务统一采用 go-sdk v1.8.0 实现 MCP 门面。
4. THE Transaction_Scope SHALL 使三服务统一采用 rapid v1.3.0 编写属性测试。
5. THE Transaction_Scope SHALL 以精确版本（`=x.y.z`）锁定上述依赖，不使用开放区间（不开 caret）。

### Requirement 5: 对外能力一律以 MCP tool 暴露

**User Story:** 作为接入 maker-cloud 的 agent，我想三服务的对外能力一律以 MCP tool 暴露，这样整事务是 AI 原生的、每个服务都能被 agent 接入。

#### Acceptance Criteria

1. THE Transaction_Scope SHALL 使 user、community、collab 各自对外提供 streamable HTTP MCP 门面。
2. THE Transaction_Scope SHALL 使三服务的每一项对外能力以 MCP tool 形态暴露，对外不先开私有 REST 协议。
3. WHERE 一个服务对外提供能力, THE 该服务 SHALL 经 MCP 门面以协议编排形态转交领域核处理，使门面不承载业务判定逻辑（壳薄核重）。

### Requirement 6: 事务级收口一致性

**User Story:** 作为验收者，我想三服务按同一套收口标准真跑验证，这样整事务一次放行时每个服务都已真绿，而非逐条声明达标。

#### Acceptance Criteria

1. THE Transaction_Scope SHALL 使每个服务领域核的 Correctness Properties 以 rapid 运行不少于 100 次迭代并真实跑全绿。
2. THE Transaction_Scope SHALL 使每个服务的 pgx 持久化层针对真实 PostgreSQL 运行集成测试。
3. IF 验证环境无 docker 以起 PostgreSQL, THEN THE Transaction_Scope SHALL 将对应 pgx 集成测试如实标记为待验证，且核 PBT 仍须真实跑全绿。
4. THE Transaction_Scope SHALL 使 user、community、collab 三服务各自 `go build` 与 `go test` 全绿。
5. THE Transaction_Scope SHALL 作为一个事务整份放行、整份实现，不切碎为多个阶段门禁分别放行。

## 事务级 MVP 范围与后置项

### 本事务 MVP 做

- Requirement 1 / 2：身份契约（EdDSA / Ed25519、`sub` 承载 user_id、验签公钥环境变量注入下游、下游不回调）跨三服务一致。
- Requirement 3：三库独占 + 编译期零依赖（事务级硬门）。
- Requirement 4：全系选型统一且精确锁版本（Go 1.27.3、pgx v5.7.2、go-sdk v1.8.0、rapid v1.3.0）。
- Requirement 5：三服务对外能力一律以 streamable HTTP MCP tool 暴露。
- Requirement 6：事务级收口一致性（核 PBT rapid ≥100 迭代真绿、pgx 集成测试针对 PG、三服务 build + test 全绿、整份一次放行）。
- 三份已审 service spec 各自 MVP 范围内的逐 service 能力（见各自 spec，本事务引用为准）。

### 本事务不做（后置，沿用三份各自翻盘条件）

- **user 后置项**：第三方 OAuth、MFA、找回密码 / 邮箱验证、权限 / 角色、用户关系、历史审计。
- **community 后置项**：点赞 / 收藏 / 评论等互动、关注关系、全文搜索 / 标签推荐、二创 / fork 溯源、审核 / 举报、排行榜、对象存储（二进制产物托管）。
- **collab 后置项**：实时推送、服务端自动合并 / CRDT / OT、离线变更队列、字段级细粒度 diff、端在线状态 / presence。
- **collab 与 iot-kit 边界（事务级重申）**：collab 同步的是归属某 user_id 的用户态数据（工程、设置），不碰设备协议、不与设备通信——设备通信归 iot-kit；将来的实时推送可复用 iot-kit 的传输层、以 collab 自定的用户数据消息语义承载，但不并入 iot-kit、不让 collab 承担设备协议 / 设备通信职责，且属后置。

后置项均不在本事务设计与实现范围内，引入任一项须先满足其对应 service spec 中挂出的翻盘条件并重开 spec。
