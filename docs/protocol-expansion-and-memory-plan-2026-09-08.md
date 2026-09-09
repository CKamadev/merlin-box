# 多协议扩展、代码审计与内存优化实施方案

日期：2026-09-08。状态：阶段 A/C/M1 已实现，SSR 后端与实机验收待验证。本次修改了运行代码，但未替换二进制、打包或部署路由器。

## 1. 结论与范围

推荐按“先修正确性与资源边界 → 补全 V2Ray 生态兼容 → 引入按需 SSR 后端 → 实机内存调优”实施。

V2Ray 是生态/内核名称，不是单一节点协议。当前已经有 VMess、VLESS 的 URI、Clash 订阅转换和手动添加入口，缺的是完整的传输层、TLS/REALITY 参数一致性及运行校验。SSR 目前没有解析或运行后端，不能仅增加一个 `ssr` 类型就宣布支持。

默认继续使用 sing-box + SmartDNS；SSR 推荐先采用可选 mihomo SOCKS 兼容后端进行验证，只在当前运行配置引用 SSR 时启动一个实例。这保留现有透明代理链，但双内核一定存在额外成本，不能先承诺省内存。若 SSR 是长期主力，后续评估互斥的 mihomo 单内核模式。

本审计覆盖订阅转换、节点保存、数据库写入、配置生成、规则下载、日志与监控，以及相关启动脚本。不是对每个文件的完整安全审计。没有读取用户节点密钥或真实订阅内容。源码目录当前没有 Git 元数据，不能提供提交基线或 Git diff。

## 2. 当前能力及缺口

| 功能 | 当前源码证据 | 需要补齐 |
| --- | --- | --- |
| SS / VMess / VLESS / Trojan / AnyTLS / Hysteria2 | `ui/server/tools/sub2box.go:882-909` 分发 URI；`:911-1100` 转换 Clash | 统一字段和错误报告，避免静默丢参数 |
| VMess URI | `sub2box.go:467-546`，支持基本 TLS、WS、gRPC | ALPN、指纹、完整传输映射、严格验证 |
| VLESS URI | `sub2box.go:788-879`，包含 flow、REALITY、WS、gRPC | gRPC serviceName、fp、ALPN、非法组合校验 |
| VLESS Clash | `sub2box.go:1059-1099` | 当前未映射 WS/gRPC，REALITY 读取 `reality.public_key`，需要兼容常见 `reality-opts.public-key/short-id` 方言并建立样例验证 |
| 手动节点 | `ui/server/handlers/node.go:37-55` | 有 VMess/VLESS/TUIC；没有 SSR；WireguardForm 文件存在不代表添加 API 支持 |
| 手动 VLESS | `ui/front/scripts-dev/utils/dialog/VlessForm.js` | 基础表单未实现 transport 管理，不能等同完整订阅能力 |
| TUIC | 添加 API 支持，URI/Clash 分发没有对应分支 | 在统一模型后补订阅解析 |
| SSR | URI/Clash 分发无对应分支 | 解析、模型、表单、兼容后端、生命周期和 UDP 验证 |

上游资料于本次查询核验：sing-box 从 1.6.0 移除了 SSR；mihomo 文档提供 SSR 配置。因此不建议降级 sing-box 获取 SSR。参见 [sing-box 弃用说明](https://sing-box.sagernet.org/deprecated/#shadowsocksr)、[mihomo SSR 配置](https://wiki.metacubex.one/config/proxies/ssr/)。

sing-box 的 V2Ray 传输层列出 HTTP、WS、QUIC、gRPC、HTTPUpgrade，不支持 mKCP 和 DomainSocket；原始 TCP 不应输出 `transport.type=tcp`。不能把所有 V2Ray/Xray 参数直接透传。参见 [官方传输说明](https://sing-box.sagernet.org/configuration/shared/v2ray-transport/)。本文不承诺 XHTTP、mKCP 或任意 V2Ray/Xray JSON 配置兼容。

## 3. 问题清单：证据、影响、修复与验收

以下“确认”表示源码路径可确认，不表示已在路由器复现。P1 应优先于扩展协议，P2 随重构实施。

### F01 · P1 · 数据库更新缺少统一事务边界（确认）

- 证据：`helper/db/subscription.go:17-48` 的 writeMu 仅保护部分 API；`helper/db/helper.go` 的 AppendNode（455）、DeleteNode（529）、SetDefaultNode（579）及多个 Save 函数直接 ReadFile/WriteFile，不使用同一锁。
- 触发：后台订阅替换与手工节点/设置保存交错，各自基于旧快照写回，后一写可覆盖前一写；直接覆盖文件还可能让读取者遇到中间内容。
- 修复：新增 `Store.Update(expectedRevision, func(*Database) error)`，所有写入、唯一性检查、默认节点调整都进入同一个临界区；读者读已提交快照。唯一临时文件、0600、写入/同步/关闭/原子替换，失败保留旧文件。
- `writeDatabase` 当前对任意 Rename 错误都会尝试 Remove 原文件，不能将其笼统称为安全回退；应按平台采用可靠替换方式，Linux rename 失败直接保留原文件。
- 验收：用 barrier 确定性交错订阅刷新/增删节点/改密码；没有丢更新、残缺 JSON、多默认或重复 ID。文件错误注入后旧数据可读取。

### F02 · P1 · 配置生成不等于可运行，且并发共用临时文件（确认）

- 证据：`handlers/runtime.go:189-204` Marshal 后直接写 `config.json.tmp` 并 Rename；没有内核 check 或配置事务锁。`sh/fun.sh:643-688` 启动前没有 check，且先停止已有实例。
- 影响：错误协议字段仍可能返回 config_applied；多个入口并发重建会争用同一临时文件；重启后才发现配置不可运行。
- 修复：统一应用协调器串行执行“快照 revision → 编译候选 → 当前内核 check → 提交 generation → 按用户配置重启 → 健康检查”。校验期间不持有数据库锁，提交时验证 revision，过期则重试或返回冲突。
- 验收：未知协议、无效 UUID/端口/TLS、重复 tag、内核缺构建特性均在替换前失败；旧配置保持可用；服务失败能回滚上一代。API 区分 saved、validated、applied、restart_requested、healthy，不把进程存在当联网正常。

### F03 · P1 · 订阅下载的目标校验与实际连接脱节（确认）

- 证据：`sub2box.go:113-126` 校验一次域名；`:155-165` 使用默认重定向行为，没有 CheckRedirect；实际拨号还会重新解析。代理 DialContext（161）忽略传入 context，规则下载（`rules.go:289`）同样如此。
- 影响：初始公网 URL 可重定向到内网；DNS 重绑定不能由预先 LookupIP 阻止；SOCKS 握手可能在请求结束后继续占用资源。属于下载链路缺口，不据此声称已经遭到攻击。
- 修复：受控下载器逐跳校验协议/地址，最多 3 跳；直连在 DialContext 内解析、检查并连接核验后的 IP，保留原 Host/SNI；SOCKS 模式也传核验后的目标 IP，不把未校验域名交给代理重新解析；使用 context-aware SOCKS 拨号、明确连接/握手期限。
- 验收：本地测试服务器覆盖公网到私网重定向、DNS 变化、IPv4/IPv6、慢响应及无响应 SOCKS；请求取消后连接和 goroutine 回落。不要以关闭证书验证解决 SNI 问题。

### F04 · P1 · 请求体和跨请求并发没有统一资源上限（确认）

- 证据：`helper/validate/helper.go` 的 BindAndValidate 直接 JSON Decode；`server/server.go:118` 使用默认 ListenAndServe；本次源码搜索未发现 MaxBytesReader 或 HTTP 超时设置。`rules.go:207` 的两个并发槽只属于单次调用，多个来源检查请求可叠加。
- 修复：JSON body 默认 256 KiB，批量导入单独允许有界的大请求；用 MaxBytesReader 在解析前截断。配置 ReadHeaderTimeout/IdleTimeout、连接上限、全局昂贵任务信号量；WebSocket 独立处理生命周期。订阅/规则更新同时只跑一个重任务，检查下载全局最多两个，队列有界且响应 busy。
- 验收：超限返回 413；并发检查 20 次仍遵守全局上限；断开请求能取消排队与执行。不声称 8 MiB 响应限制已经约束了整个进程内存。

### F05 · P1 · 协议参数静默丢失（确认）

- `sub2box.go:859-876` 的 VLESS gRPC 将 path 用作 service_name，而常见 URI 使用 serviceName；例如 `vless://<uuid>@<public-host>:443?security=tls&type=grpc&serviceName=svc` 会生成默认 `/`，而不是 svc。
- VMess/VLESS transport switch 无 default 错误分支；未知传输会生成普通连接，导入成功但协议语义改变。Trojan URI 当前只返回基础 TLS 出站，没有 WS/gRPC 映射。
- 修复：解析器返回 NodeSpec 与结构化诊断；未知必需参数/不支持的 transport 拒绝该节点，不能退化为 TCP。按协议验证 UUID、端口 1–65535、凭据、flow/传输/TLS 组合。
- 验收：URI、Clash、表单三条入口生成相同规范模型；serviceName、ALPN、WS Host/path 等 round-trip 不丢失；未知传输返回明确错误。

### F06 · P2 · 订阅刷新节点身份不稳定（确认）

- 证据：`handlers/subscription.go:177-190` 只对本次订阅局部 tag 计数；`helper/db/subscription.go:ReplaceSubscriptionNodes` 删除旧节点后追加新节点，默认节点被移除时选第一条。
- 影响：不同订阅、手工节点与内置 direct/block 可撞 tag；`x,x,x-2` 也可能碰撞；订阅顺序变化导致默认节点改变、禁用状态丢失。
- 修复：独立 node_id 与显示名称，以 source_id + 协议规范身份生成稳定标识，全库唯一 runtime tag 并保留系统前缀；刷新按身份合并用户 enabled/default，凭据变更作为明确更新；唯一性在 Store 事务内检查。
- 验收：重复名称、跨源重复、重排、节点撤销、密钥轮换均有确定结果；没有默认节点时仅选有效启用节点，无法匹配时告知用户。

### F07 · P2 · 错误日志可能携带节点凭据（确认）

- 证据：`sub2box.go:392-514` 等失败分支输出 raw URI；`subscriptionLogURL:130-136` 去掉 query 但保留可能含 token 的 path。HTTP 错误也可能包含请求 URL。
- 修复：统一脱敏日志，只写 source_id、协议、节点序号和错误码；过滤错误链中的 URL、userinfo、path/query 凭据，清理控制字符。
- 验收：用合成敏感字符串触发每类错误，日志和 API 错误中均找不到原值。

### F08 · P2 · DNS 引导快照过期与同步解析开销（确认设计风险）

- 证据：`sub2box.go:1116-1143` 为所有域名节点同步 LookupIP，仅保存一个公网 IP 到 hosts-dns；解析 URI 的 isLocalIP 也会查询 DNS。
- 影响：大量节点导入/重建时重复 DNS；hosts 固化后服务商换 IP 可能需要重新生成配置。当前使用系统 DNS，不能保证所有启动次序都无环路。
- 修复：纯解析层不做网络 I/O；编译层按域名去重并带超时解析；设计独立直连 bootstrap resolver 和 TTL/失败更新策略，保留 TLS SNI。对不能解析的节点返回诊断，不隐式关闭 TLS。
- 验收：解析失败、域名换 IP、代理与 SmartDNS 冷启动、IPv6 不可用、1000 个同域节点均可预测且有时间上限。

## 4. 协议扩展设计

### 4.1 统一中间模型与能力注册表

新增 `model/protocol/node.go`、`protocol/registry.go`、`protocol/validate.go`、`protocol/parse_uri.go`、`protocol/parse_clash.go`、`protocol/compile_singbox.go`、`protocol/compile_mihomo.go`。

NodeSpec 包含 schema_version、node_id、source_id、display_name、protocol、server、port、credentials、tls、transport、protocol_options；enabled/default 等用户偏好独立管理。凭据只在本地受限文件存储，列表摘要不返回完整密钥。不要将运行内核 JSON 当作永久数据库模型。

Registry 每个协议登记：解析格式、字段验证、所需内核/构建特性、TCP/UDP 能力、可用传输、编译器和表单字段。后端能力来自打包 manifest 与实际版本/check；启动时刷新一次，禁止每个轮询请求启动内核探测。保存节点时不能依赖前端隐藏选项保障兼容。

解析接口建议 `Parse(ctx, reader, limits) -> ParseReport{nodes, rejected, warnings}`；诊断包括节点序号、字段、错误码与脱敏信息。导入分“解析成功、可编译、已通过内核检查、联网已验证”四级。混合订阅给出逐协议计数；自动刷新若出现此前支持节点突然大量拒绝，保留旧 generation 并报错，不静默删除。

数据库迁移：旧 RawMessage 转为 schema v2，保留一次 0600 备份及原始未知字段的隔离区；未知字段不透传到内核。迁移幂等，有 migration_version；损坏数据阻止提交。回退版本时恢复对应数据库和配置，不让旧代码解释新模型。

### 4.2 VMess / VLESS / Trojan

1. VMess 支持常用 Base64 JSON 及已确认的 URI 方言；映射 add/port/id/aid/scy，严格区分数字字符串与非法端口。
2. VLESS 统一 security、flow、sni、fp、alpn、pbk、sid；REALITY 不自动改节点名称为“（不安全）”，该标签不是有效安全判断。证书校验关闭才显示相应风险状态。
3. 公共传输模型：raw TCP、WS（path/Host/early data）、gRPC（serviceName/service_name 规范化）、HTTP、HTTPUpgrade；后两项按锁定内核能力启用。QUIC 后续单独验证。
4. Clash 的 network/ws-opts/grpc-opts/reality-opts/client-fingerprint 与 URI 映射到同一模型；别名同时存在且矛盾则报错。VMess 历史字段按实际测试矩阵接受。
5. 先补后端 fixtures 与编译器，再更新 VmessForm/VlessForm/TrojanForm、NodeEditDialog、AddNodeDialog 和 SubscriptionPanel。高级字段编辑后保持完整，错误定位到字段。
6. 默认不开 multiplex，按协议明确选择并验证；不能把不同内核的 mux 参数等同。Xray 专有需求只有在真实样例、版本与内存门槛明确后才另开后端任务。

### 4.3 SSR：解析与按需运行

SSR URI 的目标格式：`ssr://Base64URL(server:port:protocol:method:obfs:passwordBase64/?params)`。兼容有/无 padding，分别解码 password、remarks、group、obfsparam、protoparam；限制解码次数、字段长度和节点大小。服务地址解析避免按冒号全切导致 IPv6 歧义；未定义方言明确拒绝。Clash SSR 使用 cipher/password/protocol/obfs/obfs-param/protocol-param 转到同一模型。

协议/加密/混淆组合用已锁定 mihomo 版本的白名单维护；首先验收实际用户样例及官方示例组合，再扩展，不能泛称所有 SSR 变体已兼容。SSR 不能自动转换成 SS。

推荐原型链路：现有 TPROXY/REDIRECT → sing-box 分流 → 本地 SOCKS 出站 → mihomo SSR 出站 → 远端。mihomo 关闭自己的 TUN、透明接管、规则订阅和非必要控制服务，仅监听 loopback；普通节点继续由 sing-box 处理。

- 单个 SSR 节点原型先跑通 TCP；多 SSR 节点使用同一 mihomo 进程的独立 loopback listener，每个 listener 固定目标节点。先用目标版本验证 listeners 的绑定能力，再定配置格式；端口由协调器分配/探测冲突，稳定映射随 generation 保存。
- UDP 必须单独验证 SOCKS UDP associate、UDP relay 绑定、mihomo 节点能力及现有 TPROXY 环境。TCP 验收不代表 UDP 支持；未通过时明确标注 TCP-only 并阻断不支持的代理 UDP，不自动直连绕过策略。
- mihomo 的远端连接必须沿现有出口免代理路径走，核对 `sh/fun.sh` 的 routing mark、OUTPUT 链和策略路由；不能只豁免本地 SOCKS 端口，否则可能自代理成环。使用专属 mark/规则并检测冲突，不固定假设所有固件一致。
- 由 runtime manifest 引用关系决定是否需要兼容进程；为避免“全部启用节点都生成”导致长期常驻，低内存模式只生成当前节点及显式路由引用的依赖闭包。切换需要重建并按现有重启策略应用。
- 生命周期：候选检查 → 兼容后端 ready → 主内核应用 → 端到端探测；停用/删除最后一个引用后回收进程和临时配置。异常只重启所属后端，复用 watchdog 退避/熔断；不使用全局 killall。
- 二进制独立可选包，锁定版本、平台、SHA256、许可及构建特性。检查 JFFS 可用空间和安装临时峰值；卸载移除自身资源且保留可导出用户数据。

备选对比：

| 路线 | 优点 | 代价/决定 |
| --- | --- | --- |
| sing-box + 按需 mihomo | SSR 能力来源明确，复用现有路由架构 | 双内核内存和 SOCKS UDP/出口环路需验证；推荐先原型 |
| 互斥 mihomo 单内核 | 消除双内核常驻，有机会减少 SSR 场景总开销 | 需重写配置、DNS、状态、启动适配；只有所有现有协议回归通过才替换 |
| 独立 SSR 客户端 | 可作为更轻的候选 | 维护状态、加密库、MTK 构建、UDP 能力未核验；当前不作为发布承诺 |
| 旧 sing-box 恢复 SSR | 改动表面较少 | 引入旧版本和维护负担，不采用 |

## 5. 内存优化实施细节

### 5.1 已有措施及仍存在的峰值

本次源码确认：规则下载单响应上限 8 MiB、单调用并发 2；规则校验用 Scanner，检查结束不保留正文。watchdog 已提供默认 300 秒采样和有界日志；ServiceLog 96 KiB，WebSocket 每连接有读限制和写超时。这些应保留。

但 `rules.go:309` 仍先 ReadAll，再 Scanner 校验，尚非网络流式解析；`updateRuleGroup:140-162` 保留整组正文到写入。若组内 n 个文件都接近上限，仅有效正文就约 n×8 MiB，未计 ReadAll 扩容、JSON、GC 和内核内存。并发 2 不能限制最终保留总量。

订阅 `sub2box.go:331-366` 同时保留 raw/解码候选、seen map、JSON 中间对象；每个候选还可能重新解码，随后转换为 map、RawMessage、缩进 JSON。8 MiB 输入不等于 8 MiB 进程峰值。没有本次 heap/RSS 实测，不给出虚构节省百分比。

### 5.2 优化顺序

| 优先级 | 改动 | 目标与约束 |
| --- | --- | --- |
| M1 | 规则响应直接进入计数 reader + Scanner | 检查只保留小缓冲；更新同时写候选文件，不把整组正文放堆中；保留单行 64 KiB 与总字节限制 |
| M1 | 全局下载/重任务调度 | 最大两个下载，一个重建/导入重任务；每个请求的信号量不能替代全局限制 |
| M1 | 订阅有界解码 | raw 上限 8 MiB、累计解码预算初值 16 MiB、最多 8 候选/4 层、单节点 64 KiB、最多 2000 节点；均为待压测的初始配置，不是已测安全值 |
| M2 | URI 行式解析、YAML 类型化结构 | 逐节点产生结果，移除重复 Base64 探测和整文 regex 编译；JSON envelope 只读支持字段但仍有总预算 |
| M2 | 数据库/配置减少副本 | 刷新一次快照一次事务，json.Encoder 写候选文件；rebuildRuntimeConfig 改返回路径/revision，避免无用 `return string(data)` |
| M2 | 活跃节点依赖闭包 | UI 可保留所有节点，运行只加载被使用的节点；兼容“全部启用”模式，明确切换需应用 |
| M3 | 日志环形缓冲和连接预算 | AppendServiceLog 当前每次拼接尾部字符串；改固定 byte ring。WebSocket 每连接 256 条缓冲应加总连接/字节限制，慢客户端丢增量并可取快照 |
| M3 | DNS/规则结构优化 | 大规则考虑预编译本地 rule-set，但必须比较 RSS 和命中行为；不要仅因二进制文件小就认定内存减少 |

规则多文件提交：下载到独立 staging generation，全部校验后切换 manifest；所有消费者按同一 generation 读取。直接逐个 rename 不能保证整组原子性。旧一代保留用于回滚，成功且无引用后清理。

注意路由器 `/tmp` 通常占 RAM；把 Go 堆正文搬到 `/tmp` 只可能降低堆/GC，不自动降低系统总占用。优先检查路径所在文件系统，实测 shmem、page cache、可用内存与闪存写入；限制 staging 总容量和并发，不用大量反复写 JFFS 换取表面 RSS 降低。

### 5.3 SmartDNS 与 Go 运行时

`conf/smartdns.conf` 当前没有显式 cache-size，不能推断默认缓存就是 OOM 根因。先记录实际 SmartDNS 版本、运行配置、RSS、缓存命中率与 DNS P95，建立小/中/默认缓存档位 A/B，对延迟恶化或查询放大设回退门槛。

GOMEMLIMIT 仅作为测量后的 Go 软限制试验，分别配置 WebUI、sing-box 和兼容后端；不能按整机 RAM 给每个进程各分同一个额度。它不限制全部进程 RSS、socket 缓冲、内核 slab 或 SmartDNS，也不能保证没有 OOM。限制过低可能造成 GC CPU 激增；不默认频繁手工 GC、drop_caches 或强制释放内存。

### 5.4 测量与发布门槛

在同一 TX-AX6000 固件、节点和规则规模下先测基线，再逐项 A/B。记录系统 MemAvailable、Shmem、Slab、Swap、OOM 增量；各进程 RSS，内核支持时补 PSS；Go 记录 heap live/inuse、alloc rate、GC CPU/pause、goroutine、FD。pprof 仅调试构建、本地受控访问，采样后关闭。

场景：空闲；500/2000 节点导入；每来源近 8 MiB 规则更新；20 个并发检查；节点切换 100 次；TCP/UDP 压力；DNS 超时；SSR 单/多节点；无 SSR 启动；24–48 小时常规运行。峰值测试用 1 秒短时采样，常态继续 300 秒采样，避免低频采样漏掉尖峰。

发布门槛建议：无新增 OOM；失败后旧配置继续有效；无 SSR 时零兼容进程；重复负载后 heap/goroutine/FD 回落且无持续增长。优化项以同负载峰值 RSS/PSS 与系统 MemAvailable 同时改善为准，并记录吞吐与 DNS P95。可先以吞吐下降不超过 5%、DNS P95 增幅不超过 10% 作评审目标，实机基线后调整；这些不是当前测试结果。无法满足整机余量时，关闭 SSR 多节点能力或转单内核路线，不用提高重启频率掩盖问题。

## 6. 实施拆分与验收

| 阶段 | 文件范围/工作 | 完成条件 | 粗估工作量 |
| --- | --- | --- | --- |
| A | helper/db、runtime 协调器、请求限制、下载器、脱敏 | F01–F04/F07 回归与故障注入通过 | 3–5 人日 |
| B | model/protocol、registry、迁移、稳定身份 | 旧数据迁移/回退、跨源去重和默认节点保留 | 2–4 人日 |
| C | VMess/VLESS/Trojan 解析、编译、表单编辑 | URI/YAML/UI 一致，锁定内核 check 与真实握手 | 3–5 人日 |
| D | SSR 解析、mihomo adapter、watchdog、打包 | 单/多节点 TCP；UDP 单独标级；停用资源回收 | 5–8 人日 |
| E | rules、订阅流式化、日志与配置副本 | M1/M2 benchmark 与整机测量达标 | 3–5 人日 |
| F | TUIC 导入、更多传输和单内核评估 | 每项独立能力矩阵、回归与发布开关 | 另行估算 |

粗估 A–E 为 16–27 人日，不含等待测试服务器/设备及至少 24–48 小时稳定性观察；按前述阶段依赖推进，不是交付日期承诺。

测试用例要求：

- 表驱动覆盖正常/损坏 Base64、URL-safe/padding、IPv6、Unicode 名称、转义 password、端口边界、缺失 UUID、未知 transport、REALITY 字段冲突和 SSR 混淆组合。
- Go fuzz 针对纯解析入口，保证不 panic、不能无限递归/超预算；DNS 和下载依赖可注入，单测不访问真实订阅。
- Store 并发/故障注入覆盖 F01/F06；配置 generation 测试覆盖 check 失败、磁盘满、revision 冲突、重启失败和回滚。
- 各内核固定版本执行 check；建立受控服务端验证 TCP/UDP/WS/gRPC/TLS/REALITY/SSR，端口可达或 ping 成功不等于协议可用。
- 在支持 race 的开发环境运行 `go test -race ./...`；常规 `go test ./...`、`go vet ./...`、Linux arm64 构建、shell 语法检查与前端正式构建。
- `go test -bench . -benchmem` + heap profile 比较规则与订阅载荷，最终以设备实际内存为准。发布按实验功能开关 → 单设备 → 小规模升级推进，保留旧包/数据/schema 回退路径。

## 7. 本次验证记录及限制

- 已完成本轮源码静态检查、括号/字符串平衡检查与上述官方协议资料核验；代码证据行号对应实施前快照，后续修改后需更新。
- Git 状态查询返回 not a git repository；没有进行 commit/push。
- Shell 语法检查通过：`merlin-box.sh`、`start_merlin_box.sh`、`sh/*.sh`、`scripts/*.sh`、`packaging/offline/merlinbox/*.sh`。使用 Git Bash 补齐 `/usr/bin:/bin` 后执行 sh -n；首次因 PATH 找不到 sh 失败，修正后退出码 0。
- 当前 PATH 没有 Go，未执行本次 Go 单测/race/vet、交叉编译、基准或真实内核 check；新增的 URI、staging、稳定身份测试文件已写入，但需在带 Go 1.25 工具链的环境执行。现有/新增测试仍不能替代 VMess/VLESS/TUIC/Trojan 真实 TCP/UDP 握手验证。
- 没有读取真实设备内存、验证安装内核版本、接入真实协议服务器或部署。本文的内存收益、SSR UDP、多 listener 绑定和固件出口 mark 均列为后续验收项，不作为完成事实。

实施顺序仍应保持“资源边界与配置正确性 → 解析兼容性 → 可选 SSR → 实机内存验收”；本轮已完成前两项的安全子集，SSR 阶段 D 的发布必须通过实际二进制能力及整机内存门槛。

## 8. 本轮实现记录（2026-09-08）

已落地并保留旧配置回退边界的部分：

- 订阅 URI/Clash 解析：VLESS/VMess/Trojan 的端口、UUID、传输层拒绝校验；gRPC `serviceName/service_name/path` 规范化；TLS 指纹、ALPN、Reality 常见字段；Trojan 的 WS/gRPC；TUIC URI/Clash 导入；未知传输不再静默降级为 TCP。
- 订阅资源边界：原始响应、候选递归、单行、节点数量均有上限；日志只保留协议/主机摘要，不输出 query、userinfo、fragment 或原始 URI。
- 下载链路：订阅重定向最多三跳并逐跳检查；直连和 SOCKS5 拨号使用 context/公网地址校验；规则响应先流式写入受限 staging 文件，再扫描校验，避免把每个来源的完整正文长期保留在 Go 堆中。
- 持久化与配置：数据库写入统一使用进程写锁、唯一临时文件、同步后原子替换；运行配置生成串行化、候选文件先 `sing-box check`（开发环境缺少本地内核时跳过），检查失败不替换当前配置。
- 节点身份：订阅节点增加基于来源与规范出站内容的稳定 `node_id`，刷新时保留已有 enabled/default 偏好；运行配置不会把该元数据透传给 sing-box。
- API/服务资源：JSON 请求体默认 256 KiB；HTTP server 设置请求头/空闲连接上限；规则/订阅重任务共享一个进程级闸门，忙时快速返回，不叠加下载峰值。

明确未宣称完成的部分：SSR 解析/ mihomo 兼容后端、WireGuard/QUIC 等未锁定内核能力、数据库 schema v2 迁移、规则组多文件 generation manifest、真实 MTK sing-box check、TCP/UDP 握手及 24–48 小时 RSS/OOM 验收。这些需要锁定二进制、受控服务端或用户路由器数据后另行验证，当前不会自动启用或部署。
