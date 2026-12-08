# 🚀 merlin-box

#### 🌐 Languages

- 简体中文
- [English](README.md)

基于 **ASUSWRT-Merlin** 路由器环境的 **sing-box + smartdns** 分流代理方案。

本仓库是 merlin-box 的 **MTK/aarch64 兼容版本线**，已在 KoolCenter 官改固件的
**华硕 TX-AX6000（MT7986/Filogic，aarch64）** 上完成验证，同时保留对固件钩子兼容的
ARM64/ARM 机型支持。MTK 路径会在启动时检测内核能力：有 TPROXY 时使用 TPROXY；
MTK 内核无法提供透明 TPROXY 时，自动回退到 IPv4 TCP REDIRECT，并安全关闭无法保证
规则不绕过的 UDP/IPv6 透明代理路径。

项目同时提供轻量的路由器运行时和适配手机的 WEB UI：

- sing-box 负责代理转发和支持的节点协议；
- SmartDNS 负责分流 DNS 与启动阶段的域名解析；
- ipset + iptables/ip6tables 负责域名、IP、设备策略和透明引流；
- WEB UI 负责节点、订阅、模式、规则、实时日志、流量采样、watchdog 和内存诊断。

本项目目标是把职责拆分清晰：

- 🛰️ sing-box 只负责代理转发
- 🌐 smartdns 负责域名解析与域名分流
- 📦 ipset + iptables/ip6tables 负责 IP 分流与透明代理引流

#### 📦 通过 KoolCenter 软件中心离线安装

TX-AX6000/MTK 路由器请在软件中心的离线安装入口导入发布包
`merlinbox_mtk_full_<version>.tar.gz`。该包包含 MTK 兼容的启动脚本、ARM64 二进制、
WEB UI、watchdog、图标和软件中心内嵌入口。`.asp` 只是软件中心展示页面，不能单独
代替完整离线安装包。安装后点击 merlin-box 图标即可进入免二次登录的内嵌 WEB UI（仅
建议在可信 LAN 中使用），在主页配置节点并启动代理。

升级时安装脚本会保留已有的 `db/db.json`、`conf/config.json` 和用户维护的 `res/` 规则；
安装过程本身不会接管 DNS 或防火墙，完成配置后再显式启动代理。

#### 🎥 快速入门教程

> 💡 **点击下方缩略图观看视频演示：**

[![视频教程](https://img.youtube.com/vi/0-dqQMX74sE/default.jpg)](https://www.youtube.com/watch?v=0-dqQMX74sE&list=PLDyvs8NWsF2w)

---

# 📋 当前功能与限制

<table>
  <thead>
    <tr>
      <th width="180">项目</th>
      <th width="120">状态</th>
      <th>说明</th>
    </tr>
  </thead>
  <tbody>
    <tr>
      <td>IPv4 / IPv6</td>
      <td>✅ 已支持</td>
      <td>
        启动时自动检测 IPv6，可用则启用，不可用则自动降级到 IPv4。<br>
        可修改 merlin-box.sh 中的 MB_ENABLE_IPV6 变量值手动禁用 IPv6。
      </td>
    </tr>
    <tr>
      <td>IPv4 / IPv6 分流</td>
      <td>✅ 已支持</td>
      <td>
        ipset + iptables/ip6tables
      </td>
    </tr>
    <tr>
      <td>屏蔽 LAN 侧 QUIC <br />UDP 443</td>
      <td>✅ 已处理</td>
      <td>
        默认拦截（DROP UDP 443），避免 UDP 直连泄露。<br>
        可修改 merlin-box.sh 中的 MB_DISABLE_QUIC_FROM_LAN 变量手动禁用拦截功能。
      </td>
    </tr>
    <tr>
      <td>smartdns 解析分流</td>
      <td>✅ 已支持</td>
      <td>
        由 smartdns 替代 dnsmasq 承担 DNS 解析与域名分流。
      </td>
    </tr>
    <tr>
      <td>广告拦截</td>
      <td>✅ 已支持</td>
      <td>
        通过配置 site-blocklist.txt 黑洞域名列表实现。
      </td>
    </tr>
    <tr>
      <td>域名黑名单</td>
      <td>✅ 已支持</td>
      <td>
        通过配置 site-blacklist.txt 黑名单域名列表使指定域名强制走代理。
      </td>
    </tr>
    <tr>
      <td>IP白名单</td>
      <td>✅ 已支持</td>
      <td>
        通过配置 ip4-whitelist.txt 和 ip6-whitelist.txt 文件实现，使指定 IP 强制直连。
      </td>
    </tr>
    <tr>
      <td>IP黑名单</td>
      <td>✅ 已支持</td>
      <td>
        通过配置 ip4-blacklist.txt 和 ip6-blacklist.txt 文件实现，使指定 IP 强制走代理。
      </td>
    </tr>
    <tr>
      <td>UDP</td>
      <td>✅ 已支持</td>
      <td>
        UDP默认是关闭的，若需要使用 UDP 代理，需要将 merlin-box.sh 中的 MB_ENABLE_UDP 变量值修改为 1。
      </td>
    </tr>
    <tr>
      <td>路由自身</td>
      <td>✅ 已支持</td>
      <td>
        仅 TCP 代理，默认关闭。需要将 merlin-box.sh 中的 MB_ENABLE_ONESELF_PROXY 变量值修改为 1。 
      </td>
    </tr>
    <tr>
      <td>设备黑名单</td>
      <td>✅ 已支持</td>
      <td>
        防止邻居蹭网误入 <b>迷失深林🌳</b> 。 在 device_blacklist.txt 中配置邻居设备的 MAC 地址即可。
      </td>
    </tr>
    <tr>
      <td>设备白名单</td>
      <td>✅ 已支持</td>
      <td>
        使用白名单可以防止未授权的来宾用户误入 <b>迷失深林🌳</b> 。 在 device_whitelist.txt 中配置常用设备 MAC 地址即可。
      </td>
    </tr>
    <tr>
      <td>节点管理</td>
      <td>✅ 已支持</td>
      <td>
        支持手工添加、编辑 JSON、启用/停用、删除、节点卡片单选并确认连接，以及从路由器本机 TCP 建连测试节点延迟；订阅节点会标记来源并可筛选。
      </td>
    </tr>
    <tr>
      <td>订阅管理</td>
      <td>✅ 已支持</td>
      <td>
        支持 HTTP(S) 订阅、AnyTLS/SS/VMess/VLESS/Trojan/Hysteria2/TUIC/Clash YAML 解析、定时刷新、节点替换和可选自动重启；VLESS/VMess/Trojan 的 WS/gRPC、TLS 指纹和 ALPN 按统一字段校验，未知传输不会静默降级。
      </td>
    </tr>
    <tr>
      <td>访问控制</td>
      <td>✅ 已支持</td>
      <td>
        支持大陆白名单、GFW 黑名单、全局代理、全局直连四种总体模式，以及按 MAC、IP/CIDR 和端口设置直连或代理例外规则。
      </td>
    </tr>
    <tr>
      <td>UI</td>
      <td>✅ 已支持</td>
      <td>
        节点/模式快速选择只放在主页；节点页提供卡片单选和确认连接。界面同时适配手机、提高文字对比度，并支持持久化日间/夜间模式切换。
      </td>
    </tr>
    <tr>
      <td>ping 代理</td>
      <td>✅ 已支持</td>
      <td>
        节点管理页可从路由器本机对已保存节点执行 TCP 建连延迟测试。
      </td>
    </tr>
  </tbody>
</table>

### 💡 说明

- UDP 代理需要上游节点支持，且 sing-box 需要配置支持 UDP 的出站。
- 路由自身的代理功能需要在 sing-box 配置中添加一条 redirect 入站。
- IPv6 需要本地网络和上游服务器均支持；MB_ENABLE_IPV6=1 时脚本会自动检测本地网络 IPv6 可用性，不可用时自动降级到 IPv4 流程。
- ⚠️脚本无法检测上游服务器是否支持 IPv6，若上游不支持 IPv6，且 MB_ENABLE_IPV6=1，由于会走IPV6优先模式，可能导致无法上网。
- QUIC 属于 UDP，无论是否开启 UDP 代理，项目均采取拦截方案（DROP UDP 443），因此会导致依赖 H3/QUIC 的网站在客户端侧无法以 QUIC 访问（通常会回退到 TCP/TLS；个别站点可能表现为打不开或异常）。
- 设备/IP 页面支持显式模式；设备模式为“全部代理、仅白名单设备代理、除黑名单设备外代理”，IP 模式为“默认分流、仅使用白名单直连、仅使用黑名单强制代理”。旧版仅通过文件存在性配置的文件仍保持兼容。
- IP 黑白名单支持单个 IP、CIDR 和尾部 `*` 通配，例如 `192.168.*`、`10.*`、`2001:db8:*`；通配符只匹配连续的地址尾部，保存时会转换为路由器可用的 CIDR。
- 访问控制默认模式为代理，可在 WEB UI 中添加 MAC、IP/CIDR 和端口例外；规则保存后需要重启代理服务才会接管新流量。
- 主页“总体运行模式”可选择大陆白名单、GFW 黑名单、全局代理或全局直连；主页上的模式和节点切换只保存配置，需要在状态面板手动重启代理后生效。大陆白名单模式让中国 IP/域名直连、其余流量代理；GFW 黑名单模式只让 GFW/黑名单命中流量代理、其余直连。两种按规则模式都会应用设备/IP/访问控制例外。
- WEB UI 使用 ./merlin-box.sh server 启动，默认端口为 17808，可以启动时指定端口号：./merlin-box.sh server 17809；也支持 ./merlin-box.sh server start|stop|restart [port] 管理服务。直接访问 17808 端口时仍使用 admin/merlinbox 登录；从软件中心打开 Module_merlinbox.asp 时会以内嵌页面免登录进入。
- 1.1.8 起内置 watchdog：每 30 秒检查 merlin-box 自己的 sing-box、SmartDNS 和 WebUI 进程；异常退出时按上次启动参数自恢复。为避免内存不足时反复拉起 sing-box，自动恢复默认每小时最多 3 次，间隔按 60/120/240 秒退避（上限 300 秒），达到上限后熔断，直到手动执行 `./merlin-box.sh watchdog reset` 或主动 `start/restart`。手动执行 `./merlin-box.sh stop` 会写入 disabled 标记并停止 watchdog，不会被自动重新启动。启动/恢复输出会限制在 `/tmp/merlin-box-boot.log` 约 128 KiB、`/tmp/merlinbox-start.log` 和 `/tmp/merlinbox-server.log` 约 128 KiB、watchdog 日志约 64 KiB。watchdog 同时以默认 5 分钟低频采样内存，写入 `/tmp/merlin-box-memory.log`（上限 128 KiB），记录 MemAvailable/Swap/OOM 计数、Shmem/Slab 拆分和 `mem_pressure` 压力等级，以及 sing-box、SmartDNS、WebUI 的 RSS、虚拟内存和线程数；它复用已有 watchdog，不会新增常驻采样进程。可执行 `./merlin-box.sh watchdog sample` 手动立即采样，`MB_MEMORY_SAMPLE_INTERVAL`（最小 60 秒）、`MB_MEMORY_LOG_FILE`、`MB_MEMORY_LOG_MAX_BYTES`、`MB_MEMORY_WARN_AVAILABLE_KB` 和 `MB_MEMORY_CRITICAL_AVAILABLE_KB` 可覆盖默认值；sing-box 输出默认也限制为 64 KiB（`MB_SINGBOX_LOG_MAX_BYTES`）。

仅用于受控 A/B 内存测试时，可在执行 `start` 时传入 `MB_SINGBOX_GOMEMLIMIT`（例如 `96MiB` 或 `off`）和 `MB_SINGBOX_GOGC`（整数或 `off`）。默认不设置这两个变量：它们不限制 socket 缓冲、SmartDNS、内核内存或整机占用，限制过低还可能增加 CPU/GC 压力；低内存 MTK 路由器应先记录基线再启用。
- 规则来源检查在校验完成后立即释放响应正文，规则行校验改为流式扫描并限制单行 64 KiB，降低更新/检查时的瞬时内存峰值；这些优化不会自动重启代理。
- 节点域名启动引导解析优先选择公网 IPv4，只有 IPv4 不存在时才回退到 IPv6；节点 TCP Ping 也采用同样的 IPv4 优先策略，避免 MTK 固件把不可用 AAAA 当成唯一地址导致 VMess/WS 节点误报超时。运行日志裁剪会保留正在写入文件的 inode，不会让 sing-box 继续写入不可见的 unlinked 文件。
- 1.1.9 新增订阅来源 Tab、订阅协议/链接转换能力说明，以及节点批量 TCP Ping 和通过当前默认节点的 Web 延迟测试。新增订阅保存后会自动同步节点但不自动重启；运行中的代理需要手动重启才会加载新配置。
---

# ⚙️ 核心运行逻辑

## 🌍 域名分流（smartdns）

- `res/chn-site.txt` 作为中国域名集合，`res/gfw-site.txt` 作为 GFW 黑名单集合
- 大陆白名单模式：命中中国域名 -> 使用中国 DNS；其他域名 -> 使用国际 DNS（默认经 socks5 代理）
- GFW 黑名单模式：命中 GFW/黑名单 -> 使用国际 DNS 并写入代理 IP 集合；其他域名 -> 使用中国 DNS
- 可在 WEB UI 的【域名控制】中维护“域名直连白名单”，或编辑 `res/site-whitelist-custom.txt`；该自定义列表在规则分流模式下优先直连，不受核心规则更新影响。fancyss 上游白/黑名单已停用。全局代理模式仍遵循全局代理策略。每行一个域名，支持 `*.example.com`。

smartdns 配置：

- 配置文件 `conf/smartdns.conf`
- 配置参考 https://pymumu.github.io/smartdns/en/configuration/

---

## 📡 IP 分流（ipset + iptables/ip6tables）

- `res/chn-ip4.txt`、`res/chn-ip6.txt` 作为 IP 网段集合
- 启动时加载到 ipset 集合：
    - IPv4：`merlinkbox_chn`
    - IPv6：`merlinkbox_chn_v6`
- 命中 IP 集合 -> 直连放行
- 未命中 -> 优先通过 sing-box TPROXY 透明代理；若 MTK 内核无法提供 TPROXY，则 IPv4 TCP 自动回退到 NAT REDIRECT（UDP/IPv6 透明代理会安全关闭，避免绕过规则）
- 若内核提供 TPROXY 但未加载独立的 `xt_socket` match，启动时会先尝试加载；仍不可用时不会误判为不兼容，当前规则继续使用不依赖该 match 的路径。

可选白名单文件：

- 在此白名单中的 IP 将被视为直连。
    - `res/ip4-whitelist.txt`
    - `res/ip6-whitelist.txt`

---

## 🚀 代理执行（sing-box）

- 入站：
    - SOCKS：`65101`（供 smartdns foreign 上游经代理解析）
    - TPROXY：`65102`（供透明代理接收）
    - REDIRECT：`65103`（供透明 TCP 重定向接收）
- 出站：在 `conf/config.json` 自行配置

sing-box（conf/config.json）配置参考：

- https://sing-box.sagernet.org/configuration/

---

# 📁 目录结构

```text
merlin-box/
├─ merlin-box.sh            # 主入口脚本（start/stop）
├─ start_merlin_box.sh      # 用于支持开机启动
├─ ui/                      # WEB UI 开发目录
│  ├─ server                # WEB UI 后端
│  └─ front                 # WEB UI 前端
├─ wwwroot/                 # WEB UI 静态资源
├─ db/                      # WEB UI 数据库
│  └─ db.json               # WEB UI 数据库文件，注意第一次拿到后修改登录用户名密码，密码是md5加密后的字符串
├─ bin/
│  ├─ sing-box              # sing-box 可执行文件
│  ├─ smartdns              # smartdns 可执行文件
│  └─ merlin-box             # WEB UI server 可执行文件
├─ conf/
│  ├─ config.json           # sing-box 配置
│  └─ smartdns.conf         # smartdns 配置
├─ scripts/
│  ├─ dnsmasq.postconf      # dnsmasq 后处理脚本（接管 53 端口时使用）
│  └─ merlinbox_watchdog.sh # 核心/WebUI 自恢复 watchdog
├─ sh/
│  ├─ fun.sh                # 核心逻辑
│  └─ tool.sh               # tool 子命令的实现
├─ tools/
│  ├─ sub2box/              # 用于将订阅转换为 sing-box 配置的工具
│  └─ update-rules/         # 规则更新脚本
└─ res/
   ├─ chn-ip4.txt           # 中国 IPv4
   ├─ chn-ip6.txt           # 中国 IPv6
   ├─ chn-site.txt          # 中国域名列表
   ├─ gfw-site.txt          # GFW 域名列表
   ├─ device_blacklist.txt  # 设备黑名单列表(设备不能走代理)
   ├─ device_whitelist.txt  # 设备白名单列表(仅允许的设备可以走代理)
   ├─ site-blocklist.txt    # 屏蔽域名列表(进入黑洞)
   ├─ site-blacklist.txt    # 黑名单域名列表(强制走代理)
   └─ site-whitelist-custom.txt # 用户自定义域名直连白名单
```

### ⚠️ 注意

- 脚本默认会在项目中找 `bin/sing-box` 与 `bin/smartdns` 来启动相关服务，并将控制台输出重定向到 `logs/sing-box.log` 和 `logs/smartdns.log`。
- 目前包含的二进制文件在下面的设备上测试通过（没有更多机型供测试）。

| 型号     | SINGBOX          | SMARTDNS         |
|----------|------------------|------------------|
| RT-BE86U | linux-arm64-musl | smartdns-aarch64 |
| RT-AC86U | linux-arm64-musl | smartdns-aarch64 |
| TX-AX6000（MTK/MT7986，AArch64） | linux-arm64-musl | smartdns-aarch64 |

---

# 🖥️ 适用环境与机型说明

- ✅ 已测试机型：RT-BE86U、RT-AC86U，以及 KoolCenter 官改固件的 TX-AX6000（MTK/MT7986，AArch64）。
- ✅ 架构支持：项目提供 ARM64（64 位）和 ARM（32 位）版本；TX-AX6000 使用 ARM64 包，不需要单独的 MTK CPU 二进制。
- ✅ 运行时检查：启动前会检查 CPU 架构、固件命令、IPv4/IPv6 TPROXY 能力并识别 MTK 机型；MTK 内核缺少 TPROXY 时使用 IPv4 TCP REDIRECT 回退，并自动关闭无法安全接管的 UDP/IPv6 透明代理。
- ✅ AnyTLS：订阅转换器支持 `anytls://` URI 和 Clash YAML 的 `type: anytls`；节点域名通过独立直连 DNS 动态解析，避免地址变更后仍连接旧 IP 或产生代理 DNS 启动环路。
- SS-ID：`https://get.ssidwork.com/api/v1/message?...` 未指定 `flag` 时自动以 `flag=anytls` 获取；显式指定的协议保持不变。旧版本可在现有订阅链接末尾追加 `&flag=anytls` 后重新同步；不能把已获取的 Shadowsocks 节点直接改名为 AnyTLS。
- ✅ 多协议边界：支持 `ss://`、VMess/VLESS/Trojan 常见 URI 与 Clash YAML、`tuic://`/`type: tuic`；订阅原文 8 MiB、候选 8 个、节点 2000 条、URI 单行 64 KiB 均有限制，解析错误和不支持的传输会逐节点拒绝。
- ⚠️ SSR：sing-box 已移除 SSR，当前版本不把 SSR URI 转成 SS，也没有随包启用 mihomo；需要单独锁定兼容后端、TCP/UDP 行为和 MTK 内存门槛后再发布。
- ⏳ 更多机型：受设备条件限制，暂未对更多机型进行测试。理论上，只要是 ASUSWRT-Merlin 系列路由器，且 CPU 架构为 ARM64 或 ARM（32 位），均可尝试运行。如遇问题，欢迎在 Issues 中反馈。
- ⚠️ 与 fancyss 等透明代理插件不要同时启动；本项目会在运行期间接管 smartdns 和 dnsmasq 的 DNS 配置，停止时会按校验值恢复原配置。
- 💾 存储空间：部分路由器的 JFFS 空间较小，虽然程序二进制文件已经经过压缩，仍可能存在空间不足的情况。建议将程序目录放在 U 盘等外部存储设备上。
- 📂 安装目录：程序支持在任意目录下运行，推荐放置于 /jffs/merlin-box 目录。

---

# 🚀 快速部署

## 📦 准备文件

1. 在 Release 页面下载与你的路由器 CPU 架构对应的程序包，并将项目文件上传至路由器。推荐放置在 /jffs/merlin-box 目录下。
2. 可选：本项目提供 ARM64（64 位） 和 ARM（32 位） 版本。如果你的路由器 CPU 架构与程序包不匹配，可以尝试从 sing-box 和 SmartDNS 项目仓库下载对应架构的二进制文件，并替换项目中的相关文件。
   - `bin/sing-box`
   - `bin/smartdns`
3. 给予执行权限（示例）：

```bash
chmod +x merlin-box.sh
chmod +x start_merlin_box.sh
chmod +x bin/sing-box
chmod +x bin/smartdns
chmod +x bin/merlin-box
chmod +x scripts/dnsmasq.postconf
```

### 软件中心离线安装（MTK）

仓库中的 `dist/merlinbox_mtk_full_1.1.9.tar.gz` 是 KoolCenter 软件中心格式的离线包，适用于 MTK/aarch64 机型（包括 TX-AX6000）。升级时安装脚本会保留已有的 `db/db.json`、`res/` 用户规则和 `conf/config.json`，不会在安装阶段自动启动服务或接管 DNS/iptables；确认配置后再执行 `/jffs/merlin-box/merlin-box.sh start`。安装后软件中心的 merlinbox 图标会打开内嵌管理页面；图标会由安装脚本复制到 `/koolshare/res/icon-merlinbox.png`，版本同时写入模块本地字段和 `softcenter_module_merlinbox_version`，避免软件中心回退显示 0.1。该入口免 merlin-box 二次登录，但仅建议在可信 LAN 内使用。主页是唯一的代理启动/停止/重启入口；新增“实时日志”页会轮询 merlin-box、sing-box、SmartDNS 日志尾部，“流量监控”页会采样非 lo 路由器接口计数，并按当前规则预判网站出站。接口计数包含直连和代理流量，不是按网站拆分的精确统计。节点页面现在按订阅来源分组，并提供批量 TCP Ping 和通过当前默认节点的 Web 延迟测试。可使用 `tools/package_offline.ps1` 重新构建该包。`.asp` 是软件中心的展示页面文件，不能代替完整离线包单独安装。

---
## ▶️启动 UI 并初始化配置（WEB UI）

1. **启动 WEB UI Server**

   ```bash
   ./merlin-box.sh server
   ```

2. **访问 WEB UI**

   在浏览器中打开：

   `http://路由器IP:17808`

3. **登录 WEB UI**

   使用默认账号登录：

    * 用户名：`admin`
    * 密码：`merlinbox`

4. **配置代理节点**

   进入【节点管理】，添加代理节点，并将需要使用的节点设置为**默认节点**。

5. **修改其它配置**

   根据实际需求调整相关配置，例如：

    * DNS 上游
    * IP 白名单 / 黑名单
    * 域名黑名单
    * 其它路由与代理相关配置

6. **启动代理**

   完成配置后，启动代理服务即可。

---

## 🔧 修改配置（脚本模式纯手动）

### 1. 修改 `conf/config.json`（sing-box 配置）

- 按你的节点信息配置 outbounds
- 确认 sing-box outbound `routing_mark` 与脚本变量一致（默认 `169`）

### 2. 修改 `conf/smartdns.conf`

- 按需替换中国/国际 DNS 上游
- 保持域名分流规则（`chn-site.txt`）

### 3. 如需额外直连 IP，可创建并维护 (可选)：

- `res/ip4-whitelist.txt`
- `res/ip6-whitelist.txt`

### 4. 如需强制代理 IP，可创建并维护 (可选)：

- `res/ip4-blacklist.txt`
- `res/ip6-blacklist.txt`

### 5. 广告拦击/屏蔽域名 (黑洞)

- `res/site-blocklist.txt`

### 6. 强制走代理域名 (黑名单)

- `res/site-blacklist.txt` 本项目此文件中收集了 Apple 相关域名，能解决访问外区苹果服务的很多问题，访问国区的小伙伴自行修改此文件。

### 7. 强制直连域名 (自定义白名单)

- `res/site-whitelist-custom.txt`：每行一个域名，支持 `*.example.com`；也可直接在 WEB UI 的【域名控制】页编辑。
- 该自定义列表由 merlin-box 独立维护，不受“更新规则”影响；fancyss 兼容规则源已停用。

### 8. 设备黑白名单 (可选)

- `res/device_blacklist.txt`：怕邻居蹭网误入迷失深林🌳，在此文件中配置邻居设备的 MAC 地址即可。
- `res/device_whitelist.txt`：使用白名单可以防止未授权的来宾用户误入迷失深林🌳，在此文件中配置常用设备 MAC 地址即可。
- 也可在 WEB UI 的【设备控制】中选择全部、仅白名单或除黑名单外模式；显式保存后会同步上述文件。

### 9. 访问控制例外（可选）

- 在 WEB UI 的【访问控制】中设置默认代理/直连策略。
- 例外来源支持 MAC、IP/CIDR 和端口，规则可分别选择直连或代理；保存后重启代理服务生效。

---

## ▶️ 启停命令

主入口命令：

```bash
./merlin-box.sh start                      #启动服务（默认参数: 1 1 0 0）
./merlin-box.sh start 1 1 0 0              #显式参数启动：IPv6 QUIC拦截 UDP 自身代理
./merlin-box.sh stop                       #停止服务
./merlin-box.sh restart                    #重启服务
./merlin-box.sh restart 1 1 0 0            #显式参数重启：IPv6 QUIC拦截 UDP 自身代理
./merlin-box.sh server                     #启动 WEB UI server（默认 start，默认端口 17808）
./merlin-box.sh server start 17809         #以指定端口启动
./merlin-box.sh server restart 17809       #重启 WEB UI server
./merlin-box.sh server stop                #停止 WEB UI server
./merlin-box.sh stop_server                #兼容旧的停止命令
./merlin-box.sh watchdog status            #查看 watchdog、代理核心和 WebUI 状态
./merlin-box.sh watchdog sample            #立即写入一条低频内存采样
./merlin-box.sh -h                         #显示帮助信息
./merlin-box.sh -v                         #显示版本信息
```

- ▶️`start`：清理旧规则 -> 启动 sing-box -> 启动 smartdns -> 重启 dnsmasq
- `start` 参数（均可选，每个参数值为 `0` 或 `1`，默认值 `1 1 0 0`）：
  - `enable_ipv6` `disable_quic_from_lan` `enable_udp` `enable_oneself_proxy`
- ⏹️ `stop`：停止 sing-box/smartdns -> 清理 iptables/ip6tables/ip rule/ipset -> 重启 dnsmasq
- `watchdog status`：查看自恢复状态和内存采样配置；`sample` 立即采样；`stop` 会关闭 watchdog 标记（如需重新启用，执行 `./merlin-box.sh start`）。

安装与卸载（开机启动）：

```bash
./merlin-box.sh install                     #安装服务使其开机启动（拨号成功后）
./merlin-box.sh uninstall                   #卸载服务禁用开机启动
```

工具命令：

```bash
./merlin-box.sh tool compress_singbox       #压缩 sing-box 可执行文件 ¹
./merlin-box.sh tool compress_smartdns      #压缩 smartdns 可执行文件 ¹
./merlin-box.sh tool show_devices           #显示当前 DHCP 租约的设备列表 
./merlin-box.sh tool update_rules           #更新规则文件 ²
./merlin-box.sh tool build_singbox          #构建 sing-box 可执行文件 ¹
./merlin-box.sh tool download_smartdns      #下载 smartdns 可执行文件 ¹
./merlin-box.sh tool download_singbox       #下载 sing-box 可执行文件 ¹
./merlin-box.sh tool sub2box                #将订阅转换为 sing-box 配置 ³
./merlin-box.sh tool -h
```

1. 命令仅在本地系统（或WSL）中执行，不能在路由器上执行。压缩依赖 upx 工具。
- 本仓库携带的二进制文件已经经过压缩。
- ⚠️压缩虽然可以明显降低文件大小，但是启动时会比原始程序要慢。
2. 规则更新有两种行为：
- 在开发模式下，会调用python脚本从三个源下载最新规则文件并覆盖本地文件。
- 在生产模式下（路由器中），使用wget从本仓库的 raw 文件下载最新规则文件并覆盖本地文件。
3. 订阅转换有两种行为：
- 在开发模式下，会调用python脚本将订阅转换为 sing-box 配置。
- 在生产模式下（路由器中），调用 merlin-box（开发中） 二进制文件进行转换。

---

# 📡 协议支持

理论上 sing-box 支持的协议，只要在 `conf/config.json` 正确配置，均可接入本方案。

---

# 🙏 参考项目

- sing-box  
  https://github.com/sagernet/sing-box

- smartdns  
  https://github.com/pymumu/smartdns

- fancyss  
  https://github.com/hq450/fancyss

---

# 📜 LICENSE

本项目基于 **GNU General Public License v3.0 (GPL-3.0)** 协议开源 - 详情请参阅 [LICENSE](LICENSE) 文件。

Copyright (C) 2026 [LandDuck](https://github.com/LandDuck/).


