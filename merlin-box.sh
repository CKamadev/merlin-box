#!/bin/sh

#
#  merlin-box - A sing-box + smartdns routing and proxy script solution for ASUSWRT-Merlin routers.
#  Copyright (C) 2026 LandDuck <https://github.com/LandDuck/>
#
#  This program is free software: you can redistribute it and/or modify
#  it under the terms of the GNU General Public License as published by
#  the Free Software Foundation, either version 3 of the License, or
#  (at your option) any later version.
#
#  This program is distributed in the hope that it will be useful,
#  but WITHOUT ANY WARRANTY; without even the implied warranty of
#  MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
#  GNU General Public License for more details.
#
#  You should have received a copy of the GNU General Public License
#  along with this program.  If not, see <https://www.gnu.org/licenses/>.
#

# 当前目录
CUR_DIR=$(cd "$(dirname "$0")"; pwd)
# 脚本名称
SCRIPT_NAME="$(basename "$0")"
# 脚本版本
SCRIPT_VERSION="1.1.16"
# PID
PID_FILE="/tmp/merlin-box.pid"

# 全局防火墙链名定义
readonly MB_DNS_CHAIN="MERLINKBOX_DNS"
readonly MB_PROXY_CHAIN="MERLINKBOX_PROXY"
readonly MB_ONESELF_CHAIN="MERLINKBOX_ONESELF"
readonly MB_DNS_CHAIN_V6="MERLINKBOX_DNS_V6"
readonly MB_PROXY_CHAIN_V6="MERLINKBOX_PROXY_V6"
readonly MB_ONESELF_CHAIN_V6="MERLINKBOX_ONESELF_V6"

# merlin-box 使用的固定端口。端口统一放在这里，避免 MTK 固件上的
# 管理页面、SmartDNS 和透明代理配置各自使用不同的旧端口。
readonly MB_SOCKS_PORT=65101
# sing-box 监听的 TPROXY 端口
readonly MB_TPROXY_PORT=65102
# sing-box 监听的 REDIRECT 端口
readonly MB_REDIRECT_PORT=65103
# IPv6 入站使用独立端口，避免 MTK 固件 bindv6only=1 时 IPv4/IPv6
# 通配符监听互相影响。
readonly MB_SOCKS_PORT_V6=65111
readonly MB_TPROXY_PORT_V6=65112
readonly MB_REDIRECT_PORT_V6=65113
# WebUI 管理页面端口
readonly MB_WEBUI_PORT=17808
# iptables 打标值与 ip rule 匹配值（一个32位无符号整数, 建议1到255）
readonly MB_FWMARK=168
# 自定义本地路由表编号 (1到32767)
readonly MB_ROUTE_TABLE=111
# 必须在 sing-box 的 outbound 中配置 （一个32位无符号整数, 建议1到255）
readonly MB_SINGBOX_OUT_MARK=169
# 进程 PID 文件。使用精确 PID 清理，避免误杀其它软件中心插件的同名进程。
readonly MB_SINGBOX_PID_FILE="/tmp/merlin-box-singbox.pid"
readonly MB_SMARTDNS_PID_FILE="/tmp/merlin-box-smartdns.pid"
# dnsmasq.postconf 状态目录。启动时只替换自己的副本，停止时按校验值安全恢复原文件。
readonly MB_DNSMASQ_POSTCONF="/jffs/scripts/dnsmasq.postconf"
readonly MB_DNSMASQ_STATE_DIR="/jffs/merlin-box-state"
readonly MB_DNSMASQ_BACKUP="${MB_DNSMASQ_STATE_DIR}/dnsmasq.postconf.orig"
readonly MB_DNSMASQ_OWNER="${MB_DNSMASQ_STATE_DIR}/dnsmasq.postconf.owner"
readonly MB_DNSMASQ_INSTALLED_MD5="${MB_DNSMASQ_STATE_DIR}/dnsmasq.postconf.md5"
readonly MB_DNSMASQ_LINK="${MB_DNSMASQ_STATE_DIR}/dnsmasq.postconf.link"
# watchdog 状态与日志。watchdog 只在 enabled 标记存在时自恢复，
# 因此手动 stop 后不会被后台进程重新拉起。
readonly MB_WATCHDOG_SCRIPT="${CUR_DIR}/scripts/merlinbox_watchdog.sh"
readonly MB_WATCHDOG_PID_FILE="/tmp/merlin-box-watchdog.pid"
readonly MB_WATCHDOG_LOG_FILE="/tmp/merlin-box-watchdog.log"
readonly MB_WATCHDOG_ENABLED_FILE="${MB_DNSMASQ_STATE_DIR}/watchdog.enabled"
readonly MB_START_OPTIONS_FILE="${MB_DNSMASQ_STATE_DIR}/start-options"
readonly MB_WEBUI_PID_FILE="/tmp/merlin-box-webui.pid"
# 轻量日志轮换 helper。它只使用 BusyBox 常见命令，供 sing-box 启动脚本
# 在追加日志前裁剪旧内容，避免调试日志无限增长。
if [ -r "$CUR_DIR/sh/log.sh" ]; then
    . "$CUR_DIR/sh/log.sh"
fi
# IP分流/白名单相关变量(直连)
readonly MB_IPSET_NAME="merlinkbox_chn"
readonly MB_IPSET_NAME_V6="merlinkbox_chn_v6"
# 用户自定义域名直连白名单解析出的地址集合（优先级高于代理黑名单）
readonly MB_IPSET_CUSTOM_NAME="merlinkbox_custom_chn"
readonly MB_IPSET_CUSTOM_NAME_V6="merlinkbox_custom_chn_v6"
# SS-ID 国内域名解析出的地址集合，位于用户强制代理集合之后、GFW 集合之前。
readonly MB_IPSET_SSID_NAME="merlinkbox_ssid_cn"
readonly MB_IPSET_SSID_NAME_V6="merlinkbox_ssid_cn_v6"
# IP分流/黑名单相关变量(强制代理)
readonly MB_IPSET_BLACKLIST_NAME="merlinkbox_blacklist"
readonly MB_IPSET_BLACKLIST_NAME_V6="merlinkbox_blacklist_v6"
# GFW 域名解析出的地址集合（仅 GFW 黑名单模式使用）
readonly MB_IPSET_GFW_NAME="merlinkbox_gfw"
readonly MB_IPSET_GFW_NAME_V6="merlinkbox_gfw_v6"
# 设备黑名单MAC地址SET NAME
readonly MB_MAC_BLACKLIST_NAME="merlinkbox_mac_blacklist"
# 设备白名单MAC地址SET NAME
readonly MB_MAC_WHITELIST_NAME="merlinkbox_mac_whitelist"
readonly MB_ACCESS_DEFAULT_MODE_FILE="${CUR_DIR}/res/access-default-mode"
readonly MB_ACCESS_RULE_FILE="${CUR_DIR}/res/access-rules.conf"
readonly MB_RUNTIME_MODE_FILE="${CUR_DIR}/res/proxy-mode"
readonly MB_CHN_IP4_FILE="${CUR_DIR}/res/chn-ip4.txt"
readonly MB_SSID_CHN_IP4_FILE="${CUR_DIR}/res/ssid-cn-ip4.txt"
readonly MB_IP4_WHITELIST_FILE="${CUR_DIR}/res/ip4-whitelist.txt" #这里面的东西不会被代理
readonly MB_IP4_BLACKLIST_FILE="${CUR_DIR}/res/ip4-blacklist.txt" #这里面的东西会被强制代理
readonly MB_CHN_IP6_FILE="${CUR_DIR}/res/chn-ip6.txt"
readonly MB_GFW_SITE_FILE="${CUR_DIR}/res/gfw-site.txt"
readonly MB_IP6_WHITELIST_FILE="${CUR_DIR}/res/ip6-whitelist.txt" #这里面的东西不会被代理
readonly MB_IP6_BLACKLIST_FILE="${CUR_DIR}/res/ip6-blacklist.txt" #这里面的东西会被强制代理
readonly MB_MAC_BLACKLIST_FILE="${CUR_DIR}/res/device_blacklist.txt" #这里面的设备不会被代理
readonly MB_MAC_WHITELIST_FILE="${CUR_DIR}/res/device_whitelist.txt" #这里面的设备会被代理
# 是否启用 IPv6 支持 (0 DISABLE, 1 ENABLE)。注意系统会检测到 IPv6 是否可用，如果不可用则会自动禁用 IPv6 支持
MB_ENABLE_IPV6=1
# 屏蔽来自局域网的QUIC协议访问 (0 不屏蔽, 1 屏蔽)
MB_DISABLE_QUIC_FROM_LAN=1
# 是否启用UDP (0 DISABLE, 1 ENABLE)
MB_ENABLE_UDP=0
# 是否启用路由自身代理 (0 DISABLE, 1 ENABLE)。需要 singbox 的 inbound 配置中有 redirect
MB_ENABLE_ONESELF_PROXY=0
# sing-box Go 堆内存软上限（默认 80MiB，可在命令行传 MB_SINGBOX_GOMEMLIMIT=off 或其它值覆盖）
MB_SINGBOX_GOMEMLIMIT="${MB_SINGBOX_GOMEMLIMIT:-80MiB}"

# 引入fun.sh脚本, ./sh/fun.sh
if [ -f "$CUR_DIR/sh/fun.sh" ]; then
    . "$CUR_DIR/sh/fun.sh"
fi

# 引入 tool.sh 脚本, ./sh/tool.sh
if [ -f "$CUR_DIR/sh/tool.sh" ]; then
    . "$CUR_DIR/sh/tool.sh"
fi

# ==========================================
# 显示帮助信息
# ==========================================
show_help() {
	cat <<EOF
用法:
  $SCRIPT_NAME <command> [args]

命令:
  start        启动服务，可选参数: [enable_ipv6] [disable_quic_from_lan] [enable_udp] [enable_oneself_proxy]
  stop         停止服务
  restart      重启服务，可选参数: [enable_ipv6] [disable_quic_from_lan] [enable_udp] [enable_oneself_proxy]
  server       管理WEBUI服务，子命令: start/stop/restart (默认start)，可选参数: [port]
  stop_server  停止WEBUI服务（兼容旧命令）
  watchdog     查看 watchdog 状态 (status)、采样内存 (sample)、停止 watchdog (stop) 或清除恢复熔断 (reset)
  install      设置 merlin-box 开机自启
  uninstall    卸载 merlin-box 开机自启
  tool         工具命令
  test         测试命令

tool 子命令:
  compress_singbox   压缩 sing-box 可执行文件
  compress_smartdns  压缩 smartdns 可执行文件
  show_devices       显示局域网 DHCP 设备列表
  update_rules       更新规则文件 (chn-ip4/ip6/site/gfw-site)
  build_singbox      编译构建 sing-box 可执行文件
  download_smartdns  下载 smartdns 可执行文件
  sub2box            将订阅链接转换为 sing-box 配置文件
  build_ui           构建 web-ui
  package            打包为tar.gz文件

test 子命令:
  print        测试彩色打印输出
  debug        测试调试函数

start 参数说明 (默认值: 1 1 0 0):
  enable_ipv6            是否启用 IPv6 (0/1)
  disable_quic_from_lan  是否屏蔽 LAN 侧 QUIC (0/1)
  enable_udp             是否启用 UDP 代理 (0/1)
  enable_oneself_proxy   是否启用路由自身代理 (0/1)

选项:
  -h, --help    显示帮助信息
  -v, --version 显示脚本版本
EOF
}

#=========================================
# 显示版本信息
#=========================================
show_version() {
  print_success "$SCRIPT_NAME version $SCRIPT_VERSION Copyright (C) 2026 LandDuck <https://github.com/LandDuck/>"
  print_warning "License GPLv3+: GNU GPL version 3 or later <https://gnu.org/licenses/gpl.html>."
  print_warning "This is free software: you are free to change and redistribute it."
  print_warning "There is NO WARRANTY, to the extent permitted by law."
}

#=========================================
# watchdog 管理
#=========================================
watchdog_process_running() {
  local watchdog_pid
  [ -s "$MB_WATCHDOG_PID_FILE" ] || return 1
  watchdog_pid="$(sed -n '1p' "$MB_WATCHDOG_PID_FILE" 2>/dev/null)"
  case "$watchdog_pid" in
    ''|*[!0-9]*) return 1 ;;
  esac
  kill -0 "$watchdog_pid" 2>/dev/null
}

start_watchdog() {
  [ -x "$MB_WATCHDOG_SCRIPT" ] || return 0

  mkdir -p "$MB_DNSMASQ_STATE_DIR" || return 1
  printf '%s\n' enabled > "$MB_WATCHDOG_ENABLED_FILE" || return 1

  # 用户主动 start/restart 表示确认重新启用自动恢复，应清除旧熔断；
  # watchdog 自恢复和 WAN 自动重启则保留计数，避免 OOM 后立即重启循环。
  if [ "${MB_WATCHDOG_SELF_HEAL:-0}" != "1" ] &&
      [ "${MB_WATCHDOG_PRESERVE_STATE:-0}" != "1" ]; then
    "$MB_WATCHDOG_SCRIPT" reset >/dev/null 2>&1 || true
  fi

  if watchdog_process_running; then
    return 0
  fi
  rm -f "$MB_WATCHDOG_PID_FILE"

  nohup "$MB_WATCHDOG_SCRIPT" loop >> "$MB_WATCHDOG_LOG_FILE" 2>&1 &
  local watchdog_pid="$!"
  printf '%s\n' "$watchdog_pid" > "$MB_WATCHDOG_PID_FILE" || return 1
  return 0
}

stop_watchdog() {
  # watchdog 自己执行恢复时会以 MB_WATCHDOG_SELF_HEAL=1 调用 start；
  # 不能在这条恢复链路中把当前 watchdog 杀掉或写成 disabled。
  if [ "${MB_WATCHDOG_SELF_HEAL:-0}" = "1" ]; then
    return 0
  fi

  mkdir -p "$MB_DNSMASQ_STATE_DIR"
  printf '%s\n' disabled > "$MB_WATCHDOG_ENABLED_FILE"

  if [ -s "$MB_WATCHDOG_PID_FILE" ]; then
    local watchdog_pid
    watchdog_pid="$(sed -n '1p' "$MB_WATCHDOG_PID_FILE" 2>/dev/null)"
    case "$watchdog_pid" in
      ''|*[!0-9]*) ;;
      *)
        if [ "$watchdog_pid" != "$$" ] && kill -0 "$watchdog_pid" 2>/dev/null; then
          kill -15 "$watchdog_pid" 2>/dev/null
          sleep 1
          kill -9 "$watchdog_pid" 2>/dev/null
        fi
        ;;
    esac
  fi
  rm -f "$MB_WATCHDOG_PID_FILE"

  if [ "${MB_WATCHDOG_PRESERVE_STATE:-0}" != "1" ]; then
    "$MB_WATCHDOG_SCRIPT" reset >/dev/null 2>&1 || true
  fi
}

migrate_runtime_ports() {
  # 1.1.5 将本地监听端口迁移到不常见端口。只替换 sing-box 的
  # listen_port 字段和 SmartDNS 的本机 SOCKS 上游，不触碰节点的 server_port。
  if [ -f "$CUR_DIR/conf/config.json" ]; then
    sed -i \
      -e 's/"listen_port"[[:space:]]*:[[:space:]]*65001/"listen_port": 65101/g' \
      -e 's/"listen_port"[[:space:]]*:[[:space:]]*65002/"listen_port": 65102/g' \
      -e 's/"listen_port"[[:space:]]*:[[:space:]]*65003/"listen_port": 65103/g' \
      -e 's/"listen_port"[[:space:]]*:[[:space:]]*65011/"listen_port": 65111/g' \
      -e 's/"listen_port"[[:space:]]*:[[:space:]]*65012/"listen_port": 65112/g' \
      -e 's/"listen_port"[[:space:]]*:[[:space:]]*65013/"listen_port": 65113/g' \
      "$CUR_DIR/conf/config.json"
  fi
  if [ -f "$CUR_DIR/conf/smartdns.conf" ]; then
    sed -i 's|127\.0\.0\.1:65001|127.0.0.1:65101|g' "$CUR_DIR/conf/smartdns.conf"
  fi
}

#=========================================
# 启动服务
#=========================================
start() {

  #如果未在路由器中执行, 直接return并给出警告
  if ! is_running_on_router; then
      print_warning "⚠️ 当前环境非路由器，无法启动 merlin-box。$1 $2 $3 $4"
      return 1
  fi

  # MTK/AArch64 与 ARM 版本共用静态核心，但仍需确认固件能力。
  if ! check_router_capabilities; then
      print_error "脚本终止执行：当前固件不满足 merlin-box 运行条件。"
      return 1
  fi

  local start_enable_ipv6="${1:-$MB_ENABLE_IPV6}"
  local start_disable_quic_from_lan="${2:-$MB_DISABLE_QUIC_FROM_LAN}"
  local start_enable_udp="${3:-$MB_ENABLE_UDP}"
  local start_enable_oneself_proxy="${4:-$MB_ENABLE_ONESELF_PROXY}"

  case "$start_enable_ipv6" in
    0|1) ;;
    *)
      print_error "错误: start 参数 enable_ipv6 只能是 0 或 1，当前值: '$start_enable_ipv6'"
      exit 1
      ;;
  esac
  case "$start_disable_quic_from_lan" in
    0|1) ;;
    *)
      print_error "错误: start 参数 disable_quic_from_lan 只能是 0 或 1，当前值: '$start_disable_quic_from_lan'"
      exit 1
      ;;
  esac
  case "$start_enable_udp" in
    0|1) ;;
    *)
      print_error "错误: start 参数 enable_udp 只能是 0 或 1，当前值: '$start_enable_udp'"
      exit 1
      ;;
  esac
  case "$start_enable_oneself_proxy" in
    0|1) ;;
    *)
      print_error "错误: start 参数 enable_oneself_proxy 只能是 0 或 1，当前值: '$start_enable_oneself_proxy'"
      exit 1
      ;;
  esac

  MB_ENABLE_IPV6="$start_enable_ipv6"
  MB_DISABLE_QUIC_FROM_LAN="$start_disable_quic_from_lan"
  MB_ENABLE_UDP="$start_enable_udp"
  MB_ENABLE_ONESELF_PROXY="$start_enable_oneself_proxy"

  migrate_runtime_ports

  # 记录最近一次有效启动参数，watchdog 自恢复时沿用用户选择，
  # 不会因为默认值变化而意外打开 IPv6/UDP/自身代理。
  mkdir -p "$MB_DNSMASQ_STATE_DIR"
  printf '%s %s %s %s\n' \
    "$MB_ENABLE_IPV6" "$MB_DISABLE_QUIC_FROM_LAN" \
    "$MB_ENABLE_UDP" "$MB_ENABLE_ONESELF_PROXY" > "$MB_START_OPTIONS_FILE"

	print_line "start merlin-box ${MB_ENABLE_IPV6} ${MB_DISABLE_QUIC_FROM_LAN} ${MB_ENABLE_UDP} ${MB_ENABLE_ONESELF_PROXY}"

  # 如果已经启用IPV6支持，使用 check_ipv6_support 函数检测当前路由是否支持IPv6，如果不支持则禁用IPv6支持
  if [ "$MB_ENABLE_IPV6" -eq 1 ]; then
    if ! check_ipv6_support; then
      print_warning "当前路由器不支持或已弃用 IPv6，自动禁用 IPv6 支持。"
      MB_ENABLE_IPV6=0
    fi
  fi

  # 选择透明代理实现。MTK/TX-AX6000 的内核通常没有 IPv4 TPROXY，
  # 此时由 setup_lan_tproxy() 自动切换到 TCP REDIRECT；UDP 透明代理
  # 和 IPv6 TPROXY 则不能安全启用，必须显式降级而不是让服务半启动。
  if ! check_and_load_tproxy; then
      print_error "脚本终止执行：透明代理能力检测失败。"
      return 1
  fi
  if [ "${MB_TPROXY_AVAILABLE:-0}" != "1" ] && [ "$MB_ENABLE_UDP" = "1" ]; then
      print_warning "⚠️ 当前固件没有 IPv4 TPROXY，已自动关闭 UDP 透明代理；TCP REDIRECT 仍可用。"
      MB_ENABLE_UDP=0
  fi
  if [ "$MB_ENABLE_IPV6" = "1" ] && [ "${MB_IPV6_TPROXY_AVAILABLE:-0}" != "1" ]; then
      print_warning "⚠️ 当前固件没有 IPv6 TPROXY，已自动关闭 IPv6 透明代理，防止 IPv6 绕过规则。"
      MB_ENABLE_IPV6=0
  fi
  # 记录降级后的实际启动参数，供 watchdog 自恢复时沿用。
  printf '%s %s %s %s\n' \
    "$MB_ENABLE_IPV6" "$MB_DISABLE_QUIC_FROM_LAN" \
    "$MB_ENABLE_UDP" "$MB_ENABLE_ONESELF_PROXY" > "$MB_START_OPTIONS_FILE"

  # 如果存在 merlin-box 的 PID 文件，说明 merlin-box 已经在运行，先停止它
  if [ -f "$PID_FILE" ]; then
    print_warning "检测到 merlin-box 已经在运行，先停止它"
    stop
    sleep 2
  fi

  # 清理iptables规则
	reset_iptables

  # 升级时保留 config.json 是必要的（其中包含用户节点与规则），但旧
  # 版本只有 IPv6 通配符入站；在 MTK 的 bindv6only=1 环境下，IPv4
  # 客户端会看到本地 SOCKS/透明代理端口拒绝连接。由同一个生产二进制
  # 只迁移 inbounds，保留其余配置，再启动核心。
  if [ -x "$CUR_DIR/bin/merlin-box" ]; then
    (cd "$CUR_DIR" && "$CUR_DIR/bin/merlin-box" tool migrate_inbounds) >/dev/null 2>&1 ||
      print_warning "⚠️ 运行配置入站迁移失败，继续使用现有配置。"
  fi

  # 启动 sing-box socks:${MB_SOCKS_PORT} tproxy:${MB_TPROXY_PORT} redirect:${MB_REDIRECT_PORT}
  if ! start_singbox; then
    print_error "❌ sing-box 启动失败，未继续接管 DNS。"
    clear_iptables
    return 1
  fi
  # 启动smartdns服务
	if ! start_smartdns; then
    print_error "❌ smartdns 启动失败，正在回滚 sing-box 与防火墙规则。"
    stop_singbox
    clear_iptables
    return 1
  fi
  # 重启dnsmasq服务
  if ! restart_dnsmasq; then
    print_error "❌ dnsmasq 重启失败，正在回滚 merlin-box。"
    stop_smartdns
    stop_singbox
    clear_iptables
    return 1
  fi

  # 保存 merlin-box 自己记录的 sing-box PID，避免 pidof 误记录其它插件实例。
  if [ -s "$MB_SINGBOX_PID_FILE" ]; then
    cp -f "$MB_SINGBOX_PID_FILE" "$PID_FILE"
  else
    print_error "❌ 未找到 merlin-box 的 sing-box PID 文件。"
    return 1
  fi

  # 核心服务成功后启动 watchdog。失败只记录警告，不影响本次代理启动。
  if ! start_watchdog; then
    print_warning "⚠️ watchdog 启动失败，本次代理仍已启动；请检查 $MB_WATCHDOG_LOG_FILE。"
  fi

  # 完成
	print_line "merlin-box complete"
}

#=========================================
# 停止服务
#=========================================
stop() {

  #如果未在路由器中执行, 直接return并给出警告
  if ! is_running_on_router; then
      print_warning "⚠️ 当前环境非路由器，无法停止 merlin-box。"
      return 1
  fi

	print_line "stop merlin-box"

  # 先停 watchdog 并写入 disabled 标记，避免手动 stop 后被自恢复逻辑重新拉起。
  stop_watchdog

	stop_singbox
	stop_smartdns
	clear_iptables
	restart_dnsmasq

	# 删除 PID 文件
	if [ -f "$PID_FILE" ]; then
    rm -f "$PID_FILE"
  fi

	print_line "merlin-box stopped"
}

#=========================================
# 重启服务
#=========================================
restart() {

  #如果未在路由器中执行, 直接return并给出警告
  if ! is_running_on_router; then
      print_warning "⚠️ 当前环境非路由器，无法重启 merlin-box。$1 $2 $3 $4"
      #print_warning "⚠️ 当前环境非路由器，无法重启 merlin-box。"
      return 1
  fi

  print_line "restart merlin-box $1 $2 $3 $4"

  # 重启期间暂停 watchdog，新的 start 成功后会重新启用它。
  stop_watchdog

  stop_singbox
  stop_smartdns
  clear_iptables
  # 删除 PID 文件
  if [ -f "$PID_FILE" ]; then
    rm -f "$PID_FILE"
  fi
  sleep 2
  start "$1" "$2" "$3" "$4"
}

#=========================================
# 测试函数
#=========================================
test_debug() {
	#reset_iptables
	#clear_iptables
	#start_singbox
	#start_smartdns
	:
}

#=========================================
# 测试彩色打印函数
#=========================================
test_print() {
  print_normal "This is a normal message."
  print_success "This is an info message."
  print_warning "This is a warning message."
  print_error "This is an error message."
  :
}

#=========================================
# 生成启动脚本 & 将 当前脚本放在 /jffs/scripts/wan-event 中以便每次拨号后自动启动
#=========================================
install() {
  print_line "设置merlin-box开机自启"

  # 目标启动脚本的绝对路径
  local boot_script="${CUR_DIR}/start_merlin_box.sh"
  # wan状态改变时触发的脚本路径
  local merlin_wan_event="/jffs/scripts/wan-event"
  local merlin_wan_event_cifs="/cifs2/scripts/wan-event"
  # u盘挂载完成后触发的脚本路径
  local merlin_wan_start="/jffs/scripts/wan-start"
  local merlin_wan_start_cifs="/cifs2/scripts/wan-start"

  print_normal "修改脚本中的 MD_ROOT_DIR 为当前目录"

  # 修改脚本中的 MD_ROOT_DIR 为当前目录
  sed -i "s|^readonly MD_ROOT_DIR=.*|readonly MD_ROOT_DIR=\"${CUR_DIR}\"|" "${boot_script}"

  print_normal "修改脚本中的 INSTALL_YEAR 为当前年份"

  # 修改脚本中的 INSTALL_YEAR 为当前年份
  sed -i "s|^readonly INSTALL_YEAR=.*|readonly INSTALL_YEAR=$(date +%Y)|" "${boot_script}"

  # 检查并开启梅林固件的 wan-event
  if [ ! -f "${merlin_wan_event}" ]; then
    print_normal "创建 merlin wan-event 脚本"
    echo "#!/bin/sh" > "${merlin_wan_event}"
    chmod +x "${merlin_wan_event}"
  fi
  if [ ! -f "${merlin_wan_event_cifs}" ]; then
    print_normal "创建 merlin wan-event 脚本 on cifs"
    echo "#!/bin/sh" > "${merlin_wan_event_cifs}"
    chmod +x "${merlin_wan_event_cifs}"
  fi
  # 检查并开启梅林固件的 wan-start
  if [ ! -f "${merlin_wan_start}" ]; then
    print_normal "创建 merlin wan-start 脚本"
    echo "#!/bin/sh" > "${merlin_wan_start}"
    chmod +x "${merlin_wan_start}"
  fi
  if [ ! -f "${merlin_wan_start_cifs}" ]; then
    print_normal "创建 merlin wan-start 脚本 on cifs"
    echo "#!/bin/sh" > "${merlin_wan_start_cifs}"
    chmod +x "${merlin_wan_start_cifs}"
  fi

  print_normal "将启动脚本添加到 merlin wan-event 和 wan-start 中"

  # 将脚本放入 wan-event 和 wan-start（先清理旧的历史写入）
  sed -i "\|${boot_script}|d" "${merlin_wan_event}"
  sed -i "\|${boot_script}|d" "${merlin_wan_event_cifs}"
  sed -i "\|${boot_script}|d" "${merlin_wan_start}"
  sed -i "\|${boot_script}|d" "${merlin_wan_start_cifs}"
  # 将 $1 $2 作为参数传递给 boot_script，并在后台异步执行
  echo "${boot_script} wan_event \"\$1\" \"\$2\" >/dev/null 2>&1 &" >> "${merlin_wan_event}"
  echo "${boot_script} wan_event \"\$1\" \"\$2\" >/dev/null 2>&1 &" >> "${merlin_wan_event_cifs}"
  echo "${boot_script} wan_start \"\$1\" >/dev/null 2>&1 &" >> "${merlin_wan_start}"
  echo "${boot_script} wan_start \"\$1\" >/dev/null 2>&1 &" >> "${merlin_wan_start_cifs}"

  print_success "merlin-box启动脚本已设置完成，wan-event 和 wan-start 已配置。"
}

#=========================================
# 卸载启动脚本 & 删除 /jffs/scripts/wan-event 中的对应行
#=========================================
uninstall() {
  print_line "卸载merlin-box开机自启"

  local boot_script="${CUR_DIR}/start_merlin_box.sh"
  local merlin_wan_event="/jffs/scripts/wan-event"
  local merlin_wan_event_cifs="/cifs2/scripts/wan-event"
  local merlin_wan_start="/jffs/scripts/wan-start"
  local merlin_wan_start_cifs="/cifs2/scripts/wan-start"

  # 从 /jffs/scripts/wan-event 中删除启动脚本行
  if [ -f "${merlin_wan_event}" ]; then
    print_normal "从 merlin wan-event 中删除启动脚本行"
    sed -i "\|${boot_script}|d" "${merlin_wan_event}"
  fi
  if [ -f "${merlin_wan_event_cifs}" ]; then
    print_normal "从 merlin wan-event on cifs 中删除启动脚本行"
    sed -i "\|${boot_script}|d" "${merlin_wan_event_cifs}"
  fi
  # 从 /jffs/scripts/wan-start 中删除启动脚本行
  if [ -f "${merlin_wan_start}" ]; then
    print_normal "从 merlin wan-start 中删除启动脚本行"
    sed -i "\|${boot_script}|d" "${merlin_wan_start}"
  fi
  if [ -f "${merlin_wan_start_cifs}" ]; then
    print_normal "从 merlin wan-start on cifs 中删除启动脚本行"
    sed -i "\|${boot_script}|d" "${merlin_wan_start_cifs}"
  fi

  print_line "merlin-box开机自启已卸载完成"
}

#=========================================
# 主函数
#=========================================
main() {
	if [ "$#" -lt 1 ]; then
		print_error "错误: 必须传入参数。"
		show_help
		exit 1
	fi

  # 根据传入的参数执行相应的操作
	case "$1" in
	  install)
  		install
  		;;
  	uninstall)
			uninstall
			;;
		test)
      case "$2" in
        print)
          test_print
          ;;
        debug)
          test_debug
          ;;
        *)
          print_error "错误: 不支持的测试子命令 '$2'"
          print_normal "可用子命令: print, debug"
          exit 1
          ;;
      esac
      ;;
		start)
      if [ "$#" -gt 5 ]; then
        print_error "错误: start 最多支持 4 个可选参数，当前传入: $(($# - 1))"
        print_normal "用法: $SCRIPT_NAME start [enable_ipv6] [disable_quic_from_lan] [enable_udp] [enable_oneself_proxy]"
        exit 1
      fi
			start "$2" "$3" "$4" "$5"
			;;
		stop)
			stop
			;;
	  server)
      case "$2" in
        start)
          start_server "$3"
          ;;
        stop)
          stop_server
          ;;
        restart)
          # start_server 会先停止已有实例，因此 restart 不需要重复执行 stop。
          start_server "$3"
          ;;
        *)
          # 保留旧用法：server [port]，以及不带参数时使用默认端口。
          start_server "$2"
          ;;
      esac
      ;;
	  stop_server)
      stop_server
      ;;
	  watchdog)
      case "$2" in
        status|sample|stop|boot|reset)
          "$MB_WATCHDOG_SCRIPT" "$2"
          ;;
        *)
          print_error "用法: $SCRIPT_NAME watchdog {status|sample|stop|boot|reset}"
          exit 1
          ;;
      esac
      ;;
    tool)
      case "$2" in
        compress_singbox)
          compress_singbox
          ;;
        compress_smartdns)
          compress_smartdns
          ;;
        show_devices)
          print_dhcp_devices
          ;;
        update_rules)
          update_rules
          ;;
        build_singbox)
          # 判断是否传入了 $3(平台)
          if [ -z "$3" ]; then
            #手动执行
            build_singbox
          else
            #由github action 自动执行
            VERSION=$(get_github_latest_release "sagernet/sing-box")
            print_warning "远程仓库最新版本: $VERSION"
            build_singbox "$VERSION" "$3"
          fi
          ;;
        download_smartdns)
          #VERSION=$(get_github_latest_release "pymumu/smartdns")
          #VERSION=$(get_github_latest_release "sagernet/sing-box")
          #print_warning "远程仓库最新版本: $VERSION"
          #download_smartdns "$VERSION" "arm64" #版本纯数字 架构arm64/arm
          # 判断是否传入了 $3(平台)
          if [ -z "$3" ]; then
            #手动执行
            download_smartdns
          else
            #由github action 自动执行
            VERSION=$(get_github_latest_release "pymumu/smartdns")
            print_warning "远程仓库最新版本: $VERSION"
            download_smartdns "$VERSION" "$3"
          fi
          ;;
        sub2box)
          subscription_to_singbox_config "$3"
          ;;
        build_ui)
          build_ui
          ;;
        package)
          package "$3"
          ;;
        -h|--help|"")
          print_normal "用法: $SCRIPT_NAME tool <subcommand>"
          print_normal "可用子命令: compress_singbox, compress_smartdns, show_devices, update_rules, build_singbox, download_smartdns, sub2box, build_ui, package"
          ;;
        *)
          print_error "错误: 不支持的工具子命令 '$2'"
          print_normal "可用子命令: compress_singbox, compress_smartdns, show_devices, update_rules, build_singbox, download_smartdns, sub2box, build_ui, package"
          exit 1
          ;;
      esac
      ;;
	  restart)
	    if [ "$#" -gt 5 ]; then
        print_error "错误: restart 最多支持 4 个可选参数，当前传入: $(($# - 1))"
        print_normal "用法: $SCRIPT_NAME restart [enable_ipv6] [disable_quic_from_lan] [enable_udp] [enable_oneself_proxy]"
        exit 1
      fi
			restart "$2" "$3" "$4" "$5"
			;;
		-h|--help)
			show_help
			;;
		-v|--version)
			show_version
			;;
		*)
			print_error "错误: 不支持的参数 '$1'"
			show_help
			exit 1
			;;
	esac
}

main "$@"
