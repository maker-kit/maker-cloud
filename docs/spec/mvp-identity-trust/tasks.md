# Implementation Plan: mvp-identity-trust（三服务一个事务的统一实现入口）

## Overview

结论先行：**这份 tasks 是 user / community / collab 三服务作为「一条身份信任链、一个事务」的统一实现入口——它只定阶段顺序与事务级收口，不复制三份已审 service tasks 的逐任务。** 三份 service tasks（user 的 mvp-account、community 的 mvp-gallery、collab 的 mvp-sync）各自逐任务、逐 Property、逐 Task Dependency Graph 均已就绪、为准；本顶层只把它们编排成四个阶段，每个阶段指向对应 service 的 tasks.md，按其自己的 Task Dependency Graph 执行，顶层一概不展开其子任务。

实现顺序 **user → community → collab**：user 是身份信任链的源头（签发者）、下游验签消费端的 user_id 唯一来源，先立身份源头再立消费端，收口链路最清晰。但须明确——**三库编译期零依赖、下游不 import user、运行期不回调**（见 design 硬门一），顺序只为收编口径清晰，不是编译/部署依赖；三服务实际可各自独立实现、独立构建，谁先谁后不改变任一方代码。

本事务整份**一次放行、一口气实现**，不切碎成多个阶段门禁分别放行（顶层 Req 6.5）。四个阶段里前三个各自以「执行该 service 全部 tasks」为单位落地其 service，第四阶段做三份作为一个事务才能校验的跨 service 收口；放行条件是四个阶段的硬门同时为绿。

实现语言 **Go 1.27.3**（三份 service design 均以具体语言 Go 落地，非伪代码，无需另选语言）。

## Tasks

- [ ] 1. 阶段一：实现 user 服务（身份信任链源头 / 签发者）
  - 执行 `services/user/docs/spec/mvp-account/tasks.md` 的**全部任务（Task 1–12）**，按其 Task Dependency Graph 调度，逐任务/逐 Property/逐子任务一概以该文件为准，顶层不复制、不改写
  - 落地内容（以该 tasks 为准，此处仅列事务级收口要点）：`services/user/go.mod`（module `.../services/user`、go 1.27）+ 三层源码（facade/account/pgrepo）+ 组装点 `cmd/user-service/main.go`
  - 核 **14 条 Correctness Properties** 以 rapid v1.3.0 各 ≥100 迭代**真实跑全绿**（内存 Repository/Hasher/Signer + 假 Clock，不依赖 docker）
  - 身份源头能力：argon2id 密码哈希 + **EdDSA/Ed25519 私钥签 JWT（`sub`=user_id）** + `account.verification_contract` 公布验签公钥
  - 静态依赖硬门（user tasks 11.1）：核不 import MCP/pgx/community/collab；`go build` + `go test` 全绿（user tasks 12.1）；无 docker 的 pgx/端到端集成如实标「待验证」，核 PBT 不受影响须真绿
  - 收编对象：`services/user/docs/spec/mvp-account/tasks.md`（Task 1–12，14 Property）
  - _Requirements: 1.1, 1.2, 1.4, 2.1, 2.3, 4.1, 4.2, 4.3, 4.4, 4.5, 5.1, 5.2, 5.3, 6.1, 6.2, 6.3, 6.4_

- [ ] 2. 阶段二：实现 community 服务（验签消费端）
  - 执行 `services/community/docs/spec/mvp-gallery/tasks.md` 的**全部任务（Task 1–12）**，按其 Task Dependency Graph 调度，逐任务/逐 Property 一概以该文件为准，顶层不复制、不改写
  - 落地内容（以该 tasks 为准）：`services/community/go.mod`（module `.../services/community`、go 1.27）+ 三层源码（facade/work/pgrepo）+ 组装点 `cmd/community-service/main.go`
  - 核 **13 条 Correctness Properties** 以 rapid v1.3.0 各 ≥100 迭代**真实跑全绿**；特别守护**删除归属 Property 12**（操作者 user_id 等于发布者才可删、不等返回无权限且作品保留）
  - 验签消费端能力：**只验签不签发**（`TokenVerifier` 仅 `Verify`、无 `Sign`），用环境变量注入的 Ed25519 公钥本地验签、从 `sub` 取 user_id，**不回调 user**
  - 静态依赖硬门（community tasks 11.1）：核不 import MCP/pgx/user/collab；`go build` + `go test` 全绿（community tasks 12.1）；无 docker 的 pgx/端到端集成如实标「待验证」，核 PBT 须真绿
  - 收编对象：`services/community/docs/spec/mvp-gallery/tasks.md`（Task 1–12，13 Property）
  - _Requirements: 1.3, 1.4, 1.5, 2.2, 2.4, 3.1, 3.2, 3.3, 3.4, 4.1, 4.2, 4.3, 4.4, 4.5, 5.1, 5.2, 5.3, 6.1, 6.2, 6.3, 6.4_

- [ ] 3. 阶段三：实现 collab 服务（验签消费端）
  - 执行 `services/collab/docs/spec/mvp-sync/tasks.md` 的**全部任务（Task 1–12）**，按其 Task Dependency Graph 调度，逐任务/逐 Property 一概以该文件为准，顶层不复制、不改写
  - 落地内容（以该 tasks 为准）：`services/collab/go.mod`（module `.../services/collab`、go 1.27）+ 三层源码（facade/syncobj/pgrepo，领域包名 `syncobj` 避开标准库 `sync`）+ 组装点 `cmd/collab-service/main.go`
  - 核 **12 条 Correctness Properties** 以 rapid v1.3.0 各 ≥100 迭代**真实跑全绿**；特别守护**并发丢更新 Property 8**（两并发同 base_version 恰一成功一冲突、最终 version 只 +1）与**版本 CAS**（一条带 `WHERE version=base AND owner=$` 的条件 UPDATE，核不做跨语句读改）
  - 验签消费端能力：**只验签不签发**，用环境变量注入的 Ed25519 公钥本地验签、从 `sub` 取 user_id，**不回调 user**
  - 静态依赖硬门（collab tasks 11.1）：核不 import MCP/pgx/user/community、领域包名无与标准库 `sync` 的冲突；`go build` + `go test` 全绿（collab tasks 12.1）；无 docker 的 pgx/端到端集成（含并发真库复核）如实标「待验证」，核 PBT（含 Property 8 内存并发建模）须真绿
  - 收编对象：`services/collab/docs/spec/mvp-sync/tasks.md`（Task 1–12，12 Property，含并发丢更新 Property 8）
  - _Requirements: 1.3, 1.4, 1.5, 2.2, 2.4, 3.1, 3.2, 3.3, 3.4, 4.1, 4.2, 4.3, 4.4, 4.5, 5.1, 5.2, 5.3, 6.1, 6.2, 6.3, 6.4_

- [ ] 4. 阶段四：事务级收口（三份作为一个事务才能校验的接缝与一致性）
  - [ ] 4.1 跨 service 端到端信任链验证（顶层 Property 1：身份信任链端到端闭合）
    - 以 user 的 `TokenSigner` 用**真实 Ed25519 私钥**为随机 user_id 签发有效 JWT，分别交给 community 的 `TokenVerifier` 与 collab 的 `TokenVerifier`（**各以环境变量注入的对应验签公钥构造**）本地验签
    - 断言：两侧验签均通过、各自从 `sub` 取回的 user_id **完全等于签入值**；验签路径**不含任何对 user 的网络回调**（Req 1.5）
    - 增加 user 不可用场景：屏蔽 user 端点后，community / collab 仍以已注入公钥独立验签并正常执行有效 JWT 对应的受保护操作；注册、登录、资料更新仅在 user 侧失败，下游不误报自身故障、不回退弱验签（Req 1.6, 1.7）
    - 以跨 service 集成验证点落地（非顶层另起内存 PBT）：用 100 次随机 user_id 的签发/验签循环增强覆盖；复核三份 service design 的 JWT 契约（EdDSA、`sub` 承载 user_id）在接缝处真对齐，不替代任一 service 内部已有的验签属性（user P14 / community P2 / collab P2 各自范围内已验）
    - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5, 1.6, 1.7, 2.2, 2.4_

  - [ ] 4.2 三 service 编译期零依赖的事务级复核（硬门一）
    - 用 `go list -deps` / `go/packages` 解析每个 service 的 import 图，并把断言写成随 `go test` 自动执行的静态门；复核 user 核不 import community/collab、community 核不 import user/collab、collab 核不 import user/community；三核均不 import 对方代码、不共享领域库（Req 3.3, 3.4）
    - 复核三库独占：各 service 连接配置只指向自己的库（user_db / community_db / collab_db），无另两库连接（Req 3.1, 3.2）——以三份冒烟/静态断言合起来覆盖
    - 事务级结论：三服务唯一耦合面是身份契约（JWT + 验签公钥）这份数据契约，编译期不可见、运行期零回调
    - _Requirements: 3.1, 3.2, 3.3, 3.4_

  - [ ] 4.3 全系选型 pin 一致性的事务级复核（硬门二）
    - 逐项对齐三份 `go.mod`：`github.com/modelcontextprotocol/go-sdk v1.8.0`、`github.com/jackc/pgx/v5 v5.7.2`、`pgregory.net/rapid v1.3.0`、Go toolchain 1.27.3
    - 断言三份版本号逐行相同、一律精确 pin（`=x.y.z`，不开 caret）（Req 4.5）
    - _Requirements: 4.1, 4.2, 4.3, 4.4, 4.5_

  - [ ] 4.4 事务级全绿收口汇总（硬门三 + Req 6）
    - 汇总断言三 service 各自 `go build ./...` 通过、`go test ./...` 全绿：user 14 Property + community 13 Property + collab 12 Property（含并发 Property 8）均 rapid ≥100 迭代真绿，三份静态依赖门通过
    - 复核对外一律 MCP：三 service 各自 streamable HTTP MCP 门面、每项能力以 MCP tool 暴露、门面壳薄不承载业务判定（Req 5.1, 5.2, 5.3，各 service design「门面委派保真」属性已守护）
    - 无 docker 起 PG 时，三份对应 pgx/端到端集成测试如实标「待验证」，核 PBT 仍须真绿（Req 6.3）；整份作为一个事务一次放行（Req 6.5）
    - Ensure all tests pass, ask the user if questions arise.
    - _Requirements: 5.1, 5.2, 5.3, 6.1, 6.2, 6.3, 6.4, 6.5_

## Notes

- **三份 service tasks 为准、不重写**：user（mvp-account）/ community（mvp-gallery）/ collab（mvp-sync）三份 tasks 的逐任务、逐 Correctness Property、逐 Task Dependency Graph 以各自文件为唯一真相；本顶层只定「阶段顺序 + 事务级收口」，不复制、不覆盖其任何子任务。要看某 service 内部怎么实现，直接读其 tasks.md。
- **标 `*` 的测试子任务已在各自 tasks 内标注**：三份 service tasks 各自把单元/属性/集成测试子任务标 `*`（可为更快 MVP 跳过），核心实现子任务不标 `*`、必须实现；顶层不在此层重复标注，执行时以各自 tasks 的 `*` 标记为准。
- **阶段顺序只为收编口径清晰，非依赖**：user → community → collab 的顺序便于先立身份源头再立消费端收口；三库编译期零依赖、下游不回调，三服务实际可独立实现、独立构建，顺序不改变任一方代码。
- **事务放行硬门（整份一次放行的条件，Req 6.5）**：①核 PBT 真绿——user 14 + community 13 + collab 12 条 Property 各 rapid ≥100 迭代真实跑全绿（含 collab 并发丢更新 Property 8）；②编译期零依赖——三份静态依赖门同时绿、三库独占、核互不 import、不共享库；③全系选型 pin 一致——三份 `go.mod` 的 go-sdk v1.8.0 / pgx v5.7.2 / rapid v1.3.0 / go 1.27.3 逐项对齐、精确 pin；④端到端信任链——顶层 Property 1（user 真签 → community/collab 环境变量公钥本地验签取回正确 user_id、不回调）跑过；⑤三 service 各自 `go build` + `go test` 全绿。五者同时成立方可整份放行。
- **身份契约单一真源**：算法、`sub`、密钥注入与不回调约束的唯一权威是顶层 design 的「身份契约的权威定义」表；service design 只解释消费方式，任何变更先改顶层表并重新报审。
- **静态零依赖门**：用 `go list -deps` / `go/packages` 解析 import 图并作为自动测试执行，不接受靠人工阅读源码代替。
- **user 不可用边界**：community / collab 继续以已注入公钥本地验签、不回调、不回退弱验签；有效 JWT 对应的下游操作照常，注册 / 登录 / 资料更新仅在 user 侧失败。
- **顶层相对三份新增的唯一测试项**是阶段四 4.1 的端到端信任链验证（Property 1）——这是三份单独都证不到、只有把三者当一个事务端到端贯通才能证的那一条；其余收口项（4.2/4.3/4.4）均为跨 service 复核已有硬门，非新写逐 service 逻辑。
- **后置项不在本事务**：三 service 各自的后置项（user 的 OAuth/MFA、community 的互动/对象存储、collab 的实时推送/CRDT 等）均不在范围；collab 不碰设备协议（归 iot-kit）。引入任一项须先满足对应 service spec 的翻盘条件并重开 spec。

## Task Dependency Graph

```json
{
  "waves": [
    { "id": 0, "tasks": ["1"] },
    { "id": 1, "tasks": ["2", "3"] },
    { "id": 2, "tasks": ["4.1", "4.2", "4.3"] },
    { "id": 3, "tasks": ["4.4"] }
  ]
}
```

> 阶段级编排说明：阶段一（user，wave 0）先立身份源头；阶段二 / 三（community / collab，wave 1）可并行——三库编译期零依赖、互不 import，建议顺序执行只为收编口径清晰，可并行实现；阶段四收口（4.1/4.2/4.3 跨 service 复核，wave 2）依赖前三阶段三服务均落地，4.4 全绿收口汇总（wave 3）依赖四阶段其余收口项全部完成。三份 service 内部的逐子任务调度一概以各自 tasks.md 的 Task Dependency Graph 为准，本图只编排事务级阶段。
