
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

# 用于打印彩色日志
readonly GREEN="\033[32m"
readonly YELLOW="\033[33m"
readonly RESET="\033[0m"
readonly RED="\033[31m"

#=========================================
# 打印 错误信息 红色
#=========================================
print_error() {
    printf "${RED}[✗] %s${RESET}\n" "$1"
}

#=========================================
# 打印 成功信息 绿色
#=========================================
print_success() {
    printf "${GREEN}[✓] %s${RESET}\n" "$1"
}

#=========================================
# 打印 警告信息 黄色
#=========================================
print_warning() {
    printf "${YELLOW}[!] %s${RESET}\n" "$1"
}

#=========================================
# 打印 普通信息 默认颜色
#=========================================
print_normal() {
    printf "%s\n" "$1"
}

#=========================================
# 打印 DHCP 租约设备列表
#=========================================
print_dhcp_devices()
{

    #如果未在路由器中执行, 直接return并给出警告
    if ! is_running_on_router; then
        print_warning "⚠️ 当前环境非路由器，无法获取 DHCP 租约设备列表。"
        return 1
    fi

    local lease_file="/var/lib/misc/dnsmasq.leases"

    if [ ! -f "$lease_file" ]; then
        print_error "DHCP lease file not found: $lease_file"
        return 1
    fi

    print_normal "DHCP Devices"
    echo "--------------------------------------------------------------------------------"
    printf "%-20s %-18s %-25s\n" "MAC" "IP" "DEVICE"
    echo "--------------------------------------------------------------------------------"

    awk '
    NF >= 5 && $1 != "duid" {
        printf "%-20s %-18s %-25s\n", $2, $3, $4
    }
    ' "$lease_file"

    echo "--------------------------------------------------------------------------------"
    print_warning "注意: 只显示 DHCP 分配过的设备"
}

# ==========================================
# 检测当前路由是否支持 IPv6
# 如果支持返回0，否则返回1
# 注意linux系统中，函数返回值为0表示成功，非0表示失败
# ==========================================
check_ipv6_support() {
    print_normal "🔍 开始检测当前路由是否支持 IPv6..."

    # 方法 A: 检测本地路由表是否有默认的 IPv6 出口路由 (最准确)
    if ip -6 route show | grep -q "default"; then
        print_success "✅ 检测到默认 IPv6 路由，当前环境支持 IPv6。"
        return 0
    fi

    print_warning "⚠️ 未检测到默认 IPv6 路由，继续尝试 IPv6 连通性检测..."

    # 方法 B: 尝试通过 IPv6 ping 阿里云 DNS 服务器 (2400:3200::1) 来判断是否有 IPv6 网络连接
    # -c 1: 发送1个包, -W 2: 超时时间2秒
    if ping6 -c 1 -W 2 2400:3200::1 >/dev/null 2>&1; then
        print_success "✅ IPv6 连通性检测通过，当前环境支持 IPv6。"
        return 0
    fi

    # 如果以上检测都失败，说明不支持或未启用 IPv6
    print_error "❌ 未检测到可用的 IPv6 路由或连通性，当前环境不支持或未启用 IPv6。"
    return 1
}

# ==========================================
# 识别路由器平台并检查运行时能力
#
# TX-AX6000 的 SoC 是 MT7986/AArch64。merlin-box 的核心程序是
# linux/arm64-musl 静态可执行文件，因此 MTK 不需要单独的 CPU 指令集
# 版本；这里检查的是固件提供的命令和 netfilter 能力。
# ==========================================
get_router_model() {
    local model
    model="$(nvram get odmpid 2>/dev/null)"
    if [ -z "$model" ]; then
        model="$(nvram get productid 2>/dev/null)"
    fi
    printf '%s\n' "$model"
}

get_router_platform() {
    local model arch
    model="$(get_router_model)"
    case "$model" in
        TX-AX6000|TUF-AX6000|TUF-AX4200Q|RT-AX57_Go|GS7|GS7_Air|GS-BE7200X|ZenWiFi_BT8P)
            printf '%s\n' "mtk"
            return 0
            ;;
    esac

    arch="$(uname -m 2>/dev/null)"
    case "$arch" in
        aarch64|arm64|armv8l)
            printf '%s\n' "arm64"
            ;;
        armv[5-8]*|arm*)
            printf '%s\n' "arm"
            ;;
        *)
            printf '%s\n' "unknown"
            ;;
    esac
}

check_router_capabilities() {
    local model arch platform cmd
    model="$(get_router_model)"
    arch="$(uname -m 2>/dev/null)"
    platform="$(get_router_platform)"

    case "$arch" in
        aarch64|arm64|armv8l|armv[5-8]*|arm*)
            ;;
        *)
            print_error "❌ 不支持的 CPU 架构: ${arch:-unknown}（需要 ARM/ARM64）"
            return 1
            ;;
    esac

    print_normal "检测到路由器: ${model:-unknown}，架构: ${arch:-unknown}，平台: ${platform}"

    for cmd in ip iptables ip6tables ipset modprobe pidof killall service usleep dos2unix md5sum readlink ln; do
        # KoolCenter 的 BusyBox ash 不提供 command -v，用 which 兼容该固件。
        if ! which "$cmd" >/dev/null 2>&1; then
            print_error "❌ 固件缺少运行依赖: $cmd"
            return 1
        fi
    done

    # MTK 官改内核（包括 TX-AX6000 当前固件）可能没有 IPv4 TPROXY，
    # 但仍支持 NAT REDIRECT。先记录能力，不在这里直接拒绝启动；
    # check_and_load_tproxy 会选择 TCP REDIRECT 回退路径。
    #
    # xt_socket 是独立的 match 扩展，可能没有随 xt_TPROXY 自动加载。
    # 当前 merlin-box 的透明代理链并不使用 -m socket，因此它缺失时
    # 不应把整个服务判定为不兼容；后续会尝试加载并记录实际能力。
    MB_SOCKET_MATCH_AVAILABLE=0
    if ! grep -qw "TPROXY" /proc/net/ip_tables_targets 2>/dev/null; then
        print_warning "⚠️ 当前内核未提供 IPv4 TPROXY，IPv4 TCP 将使用 REDIRECT 透明代理回退。"
    elif grep -qw "socket" /proc/net/ip_tables_matches 2>/dev/null; then
        MB_SOCKET_MATCH_AVAILABLE=1
    else
        if modprobe xt_socket >/dev/null 2>&1 || modprobe xt_socket.ko >/dev/null 2>&1; then
            :
        fi
        if grep -qw "socket" /proc/net/ip_tables_matches 2>/dev/null; then
            MB_SOCKET_MATCH_AVAILABLE=1
            print_success "✅ 已加载 IPv4 socket 匹配模块。"
        else
            print_warning "⚠️ 当前内核提供 TPROXY，但未提供 socket 匹配模块；继续使用不依赖 socket match 的透明代理规则。"
        fi
    fi

    # IPv6 仍然优先使用 TPROXY；若内核没有该目标，启动时会安全关闭
    # IPv6 透明代理，避免 IPv6 流量绕过规则。
    if [ "${MB_ENABLE_IPV6:-0}" = "1" ] && ! grep -qw "TPROXY" /proc/net/ip6_tables_targets 2>/dev/null; then
        print_warning "⚠️ 当前内核未提供 IPv6 TPROXY，启动时将关闭 IPv6 透明代理。"
    fi
    return 0
}

# ==========================================
# 检测并加载当前路由内核的 TPROXY 模块
# 如果支持并加载成功返回0，否则返回1
# 注意linux系统中，函数返回值为0表示成功，非0表示失败
# ==========================================
check_and_load_tproxy() {
    print_normal "🔍 开始检测并加载 TPROXY 模块..."

    # 每次 start 都重新探测，避免 watchdog 或升级后的新 shell 继承旧判断。
    MB_TPROXY_AVAILABLE=0
    MB_IPV6_TPROXY_AVAILABLE=0

    # 方法 A: 尝试直接加载 xt_TPROXY 和独立的 xt_socket 模块。
    if modprobe xt_TPROXY >/dev/null 2>&1 || modprobe xt_TPROXY.ko >/dev/null 2>&1; then
        :
    fi
    if modprobe xt_socket >/dev/null 2>&1 || modprobe xt_socket.ko >/dev/null 2>&1; then
        :
    fi

    if grep -qw "TPROXY" /proc/net/ip_tables_targets 2>/dev/null; then
        MB_TPROXY_AVAILABLE=1
        print_success "✅ 当前环境支持 IPv4 TPROXY。"
    else
        # 方法 B: 仅用于诊断；MTK 无模块是正常的，不能阻止 TCP REDIRECT
        # 继续运行。UDP 透明代理会在 start 中被禁用并给出明确提示。
        if find /lib/modules/$(uname -r) -type f -name '*TPROXY*' 2>/dev/null | grep -q .; then
            print_warning "⚠️ 找到 TPROXY 模块文件，但当前内核目标仍不可用。"
        else
            print_warning "⚠️ 未找到可用的 IPv4 TPROXY，使用 NAT REDIRECT 回退（仅 TCP）。"
        fi
    fi

    if grep -qw "socket" /proc/net/ip_tables_matches 2>/dev/null; then
        MB_SOCKET_MATCH_AVAILABLE=1
    else
        MB_SOCKET_MATCH_AVAILABLE=0
        print_warning "⚠️ 未检测到 socket 匹配模块；当前规则不依赖该 match，继续启动。"
    fi

    if grep -qw "TPROXY" /proc/net/ip6_tables_targets 2>/dev/null; then
        MB_IPV6_TPROXY_AVAILABLE=1
    fi

    # 没有 TPROXY 不是致命错误：fancyss 在 MTK 上也以 NAT REDIRECT 承担
    # TCP 透明代理；只有 UDP 透明代理和 IPv6 TPROXY 会被关闭。
    return 0
}

#=========================================
# 打印分隔线
#=========================================
print_line() {
    local text="$1"
    local width=50
    local symbol="="

    # 计算两侧需要的符号数量
    local text_len=${#text}
    local side_len=$(( (width - text_len) / 2 ))

    # 构建左右两侧的符号串
    local sides=$(printf "%0${side_len}d" 0 | tr '0' "$symbol")

    echo "${sides}${text}${sides}"
}

# =========================================
# 判断规则文件是否包含至少一条有效（非空、非注释）记录。
# 不能只用 -f：安装包会携带注释说明文件，空白设备白名单若被当成
# 已启用，会让所有来源都命中“非白名单 RETURN”，从而完全绕过代理。
# =========================================
file_has_rule_entries() {
    local file="$1"
    [ -f "$file" ] || return 1
    awk '
        {
            line=$0
            sub(/[[:space:]]*#.*/, "", line)
            gsub(/[[:space:]]/, "", line)
            if (line != "") { found=1; exit }
        }
        END { exit(found ? 0 : 1) }
    ' "$file"
}

# ==========================================
# 按进程名清理正在运行的进程
# 找到目标进程后优先使用 killall，再补充按 PID 精准清理残留进程
# 用法: kill_process_by_name "chinadns-ng"
# ==========================================
kill_process_by_name() {
    local process_name="$1"
    local process_pid

    if [ -z "$process_name" ]; then
        print_warning "⚠️ 未传入进程名，跳过清理。"
        return 1
    fi

    if ps | grep -v grep | grep -q "$process_name"; then
        print_normal "🔍 侦测到正在运行的 $process_name 进程，正在清理..."
        killall -9 "$process_name" 2>/dev/null

        process_pid=$(ps | grep -v grep | grep "$process_name" | awk '{print $1}')
        if [ ! -z "$process_pid" ]; then
            kill -9 $process_pid 2>/dev/null
        fi

        sleep 2
        print_success "✅ $process_name 进程已清理。"
    else
        print_normal "🔍 未发现运行中的 $process_name 进程，跳过。"
    fi
}

# ==========================================
# 重启 dnsmasq 服务
# ==========================================
restart_dnsmasq(){
    print_line "restarting dnsmasq"

    local OLD_PID=$(pidof dnsmasq)
    if [ -n "${OLD_PID}" ];then
      print_warning "⚠️ 当前dnsmasq正常运行中，pid: ${OLD_PID}，准备重启！"
    else
      print_normal "🔍 当前dnsmasq未运行，尝试重启！"
    fi

    print_normal "⏳ 执行dnsmasq重启服务..."
    # ASUSWRT 的 service restart_dnsmasq 可能会等待 dnsmasq 的旧实例
    # 完整退出，某些 MTK 固件上该调用不会及时返回。若同步等待，
    # start/restart 会永远停在这里，后续的 merlin-box PID、watchdog
    # 和透明代理规则都不会完成。fancyss 也采用后台触发再轮询进程的
    # 方式；标准输出已重定向，因此不会留下继承的 WebUI 管道。
    service restart_dnsmasq >/dev/null 2>&1 &

    local DPID
    local i=50
    until [ -n "${DPID}" ]; do
      i=$(($i - 1))
      DPID=$(pidof dnsmasq)
      if [ "$i" -lt 1 ]; then
        print_error "❌ dnsmasq重启失败，请检查你的dnsmasq配置！"
        return 1
      fi
      usleep 250000
    done

    #print_line "dnsmasq complete"
}

# ==========================================
# 进程隔离辅助函数
#
# 软件中心中可能同时存在其它插件的 sing-box/smartdns。这里仅依据
# 自己记录的 PID 或完整可执行路径清理进程，绝不按通用进程名 killall。
# ==========================================
process_matches_path() {
    local process_pid="$1"
    local expected_path="$2"
    local command_line

    case "$process_pid" in
        ''|*[!0-9]*) return 1 ;;
    esac
    [ -d "/proc/$process_pid" ] || return 1

    command_line="$(tr '\000' ' ' < "/proc/$process_pid/cmdline" 2>/dev/null)"
    case "$command_line" in
        "$expected_path"|"$expected_path "*) return 0 ;;
    esac
    return 1
}

find_process_pids_by_path() {
    local expected_path="$1"
    local proc_file process_pid

    for proc_file in /proc/[0-9]*/cmdline; do
        [ -r "$proc_file" ] || continue
        process_pid="${proc_file#/proc/}"
        process_pid="${process_pid%/cmdline}"
        if process_matches_path "$process_pid" "$expected_path"; then
            printf '%s\n' "$process_pid"
        fi
    done
}

find_process_pids_by_basename() {
    local expected_name="$1"
    local proc_file process_pid first_arg

    for proc_file in /proc/[0-9]*/cmdline; do
        [ -r "$proc_file" ] || continue
        process_pid="${proc_file#/proc/}"
        process_pid="${process_pid%/cmdline}"
        first_arg="$(tr '\000' '\n' < "$proc_file" 2>/dev/null | sed -n '1p')"
        case "$first_arg" in
            "$expected_name"|*/"$expected_name")
                printf '%s\n' "$process_pid"
                ;;
        esac
    done
}

is_process_path_running() {
    local expected_path="$1"
    local process_pid

    for process_pid in $(find_process_pids_by_path "$expected_path"); do
        return 0
    done
    return 1
}

terminate_process_pid() {
    local process_pid="$1"
    local process_label="$2"

    case "$process_pid" in
        ''|*[!0-9]*) return 1 ;;
    esac
    if ! kill -0 "$process_pid" 2>/dev/null; then
        return 1
    fi

    print_normal "🔄 正在停止 merlin-box 自己的 ${process_label} 进程 (PID: ${process_pid})..."
    kill -15 "$process_pid" 2>/dev/null
    sleep 1
    if kill -0 "$process_pid" 2>/dev/null; then
        kill -9 "$process_pid" 2>/dev/null
        sleep 1
    fi

    if kill -0 "$process_pid" 2>/dev/null; then
        print_warning "⚠️ ${process_label} (PID: ${process_pid}) 仍在运行。"
        return 1
    fi
    return 0
}

stop_owned_process() {
    local pid_file="$1"
    local expected_path="$2"
    local process_label="$3"
    local process_pid
    local process_pids
    local stopped=0

    if [ -f "$pid_file" ]; then
        process_pid="$(sed -n '1p' "$pid_file" 2>/dev/null)"
        if process_matches_path "$process_pid" "$expected_path"; then
            if terminate_process_pid "$process_pid" "$process_label"; then
                stopped=1
            fi
        elif [ -n "$process_pid" ]; then
            print_warning "⚠️ ${process_label} PID 文件指向的进程不是 merlin-box 自己的实例，已忽略。"
        fi
        rm -f "$pid_file"
    fi

    # 兼容升级前没有 PID 文件的旧实例；只按完整路径匹配。
    process_pids="$(find_process_pids_by_path "$expected_path")"
    for process_pid in $process_pids; do
        [ "$process_pid" = "$$" ] && continue
        if process_matches_path "$process_pid" "$expected_path"; then
            if terminate_process_pid "$process_pid" "$process_label"; then
                stopped=1
            fi
        fi
    done

    if [ "$stopped" -eq 1 ]; then
        return 0
    fi
    return 1
}

# ==========================================
# dnsmasq.postconf 安全接管与恢复
#
# fancyss/其它插件也可能使用同一个 /jffs/scripts/dnsmasq.postconf。
# 启动时备份原文件，停止时仅当文件仍是我们安装的版本才恢复，避免覆盖
# 其它插件在 merlin-box 运行期间写入的新配置。
# ==========================================
file_md5() {
    [ -f "$1" ] || return 1
    md5sum "$1" 2>/dev/null | awk 'NR == 1 { print $1 }'
}

prepare_dnsmasq_postconf() {
    local postconf="${MB_DNSMASQ_POSTCONF:-/jffs/scripts/dnsmasq.postconf}"
    local state_dir="${MB_DNSMASQ_STATE_DIR:-/jffs/merlin-box-state}"
    local backup_file="${MB_DNSMASQ_BACKUP:-${state_dir}/dnsmasq.postconf.orig}"
    local owner_file="${MB_DNSMASQ_OWNER:-${state_dir}/dnsmasq.postconf.owner}"
    local md5_file="${MB_DNSMASQ_INSTALLED_MD5:-${state_dir}/dnsmasq.postconf.md5}"
    local link_file="${MB_DNSMASQ_LINK:-${state_dir}/dnsmasq.postconf.link}"
    local source_file="${CUR_DIR}/scripts/dnsmasq.postconf"
    local owner source_md5 link_target

    [ -f "$source_file" ] || {
        print_error "❌ 未找到 merlin-box 自带的 dnsmasq.postconf。"
        return 1
    }
    source_md5="$(file_md5 "$source_file")"
    [ -n "$source_md5" ] || {
        print_error "❌ 无法计算 dnsmasq.postconf 校验值。"
        return 1
    }

    if ! mkdir -p "$state_dir"; then
        print_error "❌ 无法创建 dnsmasq.postconf 状态目录: $state_dir"
        return 1
    fi

    if [ ! -f "$owner_file" ]; then
        if [ -L "$postconf" ]; then
            link_target="$(readlink "$postconf" 2>/dev/null)"
            if [ -z "$link_target" ]; then
                print_error "❌ 无法读取现有 dnsmasq.postconf 符号链接，已取消替换。"
                return 1
            fi
            printf '%s\n' existing_symlink > "$owner_file"
            printf '%s\n' "$link_target" > "$link_file"
        elif [ -f "$postconf" ]; then
            if ! cp -f "$postconf" "$backup_file"; then
                print_error "❌ 无法备份现有 dnsmasq.postconf，已取消替换。"
                return 1
            fi
            printf '%s\n' existing > "$owner_file"
        elif [ -e "$postconf" ]; then
            print_error "❌ dnsmasq.postconf 不是普通文件或符号链接，已取消替换。"
            return 1
        else
            printf '%s\n' absent > "$owner_file"
        fi
    fi

    owner="$(sed -n '1p' "$owner_file" 2>/dev/null)"
    case "$owner" in
        existing)
            if [ ! -f "$backup_file" ]; then
                print_error "❌ dnsmasq.postconf 备份状态不完整，已取消替换。"
                return 1
            fi
            ;;
        existing_symlink)
            if [ ! -s "$link_file" ]; then
                print_error "❌ dnsmasq.postconf 符号链接备份状态不完整，已取消替换。"
                return 1
            fi
            ;;
        absent) ;;
        *)
            print_error "❌ 无法识别 dnsmasq.postconf 所有者状态，已取消替换。"
            return 1
            ;;
    esac

    # cp 在部分 BusyBox 版本上会跟随符号链接，因此先解除链接再写入自己的文件。
    [ -L "$postconf" ] && rm -f "$postconf"
    if ! cp -f "$source_file" "$postconf"; then
        print_error "❌ 无法部署 merlin-box 的 dnsmasq.postconf。"
        return 1
    fi
    if ! chmod 755 "$postconf" 2>/dev/null; then
        print_error "❌ 无法设置 dnsmasq.postconf 的执行权限。"
        rm -f "$postconf"
        return 1
    fi
    printf '%s\n' "$source_md5" > "$md5_file"
    print_success "✅ 已保存并接管 dnsmasq.postconf（停止时按校验值恢复）。"
    return 0
}

restore_dnsmasq_postconf() {
    local postconf="${MB_DNSMASQ_POSTCONF:-/jffs/scripts/dnsmasq.postconf}"
    local state_dir="${MB_DNSMASQ_STATE_DIR:-/jffs/merlin-box-state}"
    local backup_file="${MB_DNSMASQ_BACKUP:-${state_dir}/dnsmasq.postconf.orig}"
    local owner_file="${MB_DNSMASQ_OWNER:-${state_dir}/dnsmasq.postconf.owner}"
    local md5_file="${MB_DNSMASQ_INSTALLED_MD5:-${state_dir}/dnsmasq.postconf.md5}"
    local link_file="${MB_DNSMASQ_LINK:-${state_dir}/dnsmasq.postconf.link}"
    local owner expected_md5 current_md5 link_target

    if [ ! -f "$owner_file" ]; then
        print_normal "🔍 未发现 merlin-box 的 dnsmasq.postconf 接管状态，无需恢复。"
        return 0
    fi

    owner="$(sed -n '1p' "$owner_file" 2>/dev/null)"
    expected_md5="$(sed -n '1p' "$md5_file" 2>/dev/null)"
    current_md5="$(file_md5 "$postconf" 2>/dev/null)"
    if [ -z "$expected_md5" ] || [ "$current_md5" != "$expected_md5" ]; then
        print_warning "⚠️ dnsmasq.postconf 已被其它进程修改，保留现状，不覆盖其内容。"
        return 1
    fi

    case "$owner" in
        existing)
            if ! cp -f "$backup_file" "$postconf"; then
                print_error "❌ 无法恢复原 dnsmasq.postconf，备份仍保留在 $backup_file。"
                return 1
            fi
            print_success "✅ 已恢复 merlin-box 启动前的 dnsmasq.postconf。"
            ;;
        existing_symlink)
            link_target="$(sed -n '1p' "$link_file" 2>/dev/null)"
            if [ -z "$link_target" ]; then
                print_error "❌ 无法读取原 dnsmasq.postconf 符号链接，备份仍保留在 $link_file。"
                return 1
            fi
            rm -f "$postconf"
            if ! ln -sf "$link_target" "$postconf"; then
                print_error "❌ 无法恢复原 dnsmasq.postconf 符号链接，备份仍保留在 $link_file。"
                return 1
            fi
            print_success "✅ 已恢复 merlin-box 启动前的 dnsmasq.postconf 符号链接。"
            ;;
        absent)
            rm -f "$postconf"
            print_success "✅ 已移除 merlin-box 临时安装的 dnsmasq.postconf。"
            ;;
        *)
            print_error "❌ 无法识别 dnsmasq.postconf 所有者状态，未执行恢复。"
            return 1
            ;;
    esac

    rm -f "$backup_file" "$owner_file" "$md5_file" "$link_file"
    rmdir "$state_dir" 2>/dev/null
    return 0
}

# ==========================================
# 启动 sing-box 服务
# ==========================================
start_singbox() {
    # 相关路径
    local SINGBOX_BIN="${CUR_DIR}/bin/sing-box"
    local SINGBOX_CONF="${CUR_DIR}/conf/config.json"
    local SINGBOX_LOG="${CUR_DIR}/logs/sing-box.log"
    local SINGBOX_PID_FILE="${MB_SINGBOX_PID_FILE:-/tmp/merlin-box-singbox.pid}"
    local SINGBOX_LOG_MAX_BYTES="${MB_SINGBOX_LOG_MAX_BYTES:-65536}"
    local singbox_gomemlimit="${MB_SINGBOX_GOMEMLIMIT:-80MiB}"
    local singbox_gogc="${MB_SINGBOX_GOGC:-}"
    local launched_pid actual_pid

    case "$SINGBOX_LOG_MAX_BYTES" in
        ''|*[!0-9]*)
            SINGBOX_LOG_MAX_BYTES=65536
            ;;
    esac
    if ! cd "$CUR_DIR"; then
        print_error "❌ 无法进入 merlin-box 目录：$CUR_DIR"
        return 1
    fi

    print_line "starting singbox"

    # 只清理 merlin-box 自己的实例，不能误杀软件中心其它插件的 sing-box。
    if stop_owned_process "$SINGBOX_PID_FILE" "$SINGBOX_BIN" "sing-box"; then
        sleep 1
    fi

    # 检查核心文件是否存在
    if [ ! -f "$SINGBOX_BIN" ]; then
        print_error "❌ 错误：在当前目录未找到 sing-box 二进制执行文件！"
        return 1
    fi

    if [ ! -f "$SINGBOX_CONF" ]; then
        print_error "❌ 错误：在当前目录未找到 config.json 配置文件！"
        return 1
    fi

    # 防御性创建日志文件夹，防止 nonexistent directory 报错
    mkdir -p "${CUR_DIR}/logs"
    # sing-box 默认配置只记录 error，但升级/调试时可能临时打开更详细日志。
    # 追加前先裁剪旧内容，保证 JFFS 与 page cache 不会因日志无限增长。
    mb_rotate_log_file "$SINGBOX_LOG" "$SINGBOX_LOG_MAX_BYTES" >/dev/null 2>&1 || true

    # 启动 sing-box 并将日志追加到当前目录，且在后台长效运行。
    # GOMEMLIMIT/GOGC 仅在显式传入时启用，默认保持 sing-box 原有运行时策略。
    print_normal "🚀 正在后台启动 sing-box 纯代理火箭..."
    case "$singbox_gomemlimit" in
        ''|off|[0-9]*B|[0-9]*KiB|[0-9]*MiB|[0-9]*GiB)
            case "$singbox_gogc" in
                ''|off|[0-9]*)
                    if [ -n "$singbox_gomemlimit" ] && [ -n "$singbox_gogc" ]; then
                        GOMEMLIMIT="$singbox_gomemlimit" GOGC="$singbox_gogc" nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    elif [ -n "$singbox_gomemlimit" ]; then
                        GOMEMLIMIT="$singbox_gomemlimit" nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    elif [ -n "$singbox_gogc" ]; then
                        GOGC="$singbox_gogc" nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    else
                        nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    fi
                    ;;
                *)
                    print_warning "⚠️ 忽略无效 MB_SINGBOX_GOGC=$singbox_gogc（应为 off 或整数）。"
                    if [ -n "$singbox_gomemlimit" ]; then
                        GOMEMLIMIT="$singbox_gomemlimit" nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    else
                        nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    fi
                    ;;
            esac
            ;;
        *)
            print_warning "⚠️ 忽略无效 MB_SINGBOX_GOMEMLIMIT=$singbox_gomemlimit（示例：96MiB 或 off）。"
            case "$singbox_gogc" in
                ''|off|[0-9]*)
                    if [ -n "$singbox_gogc" ]; then
                        GOGC="$singbox_gogc" nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    else
                        nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    fi
                    ;;
                *)
                    print_warning "⚠️ 同时忽略无效 MB_SINGBOX_GOGC=$singbox_gogc。"
                    nohup "$SINGBOX_BIN" run -c "$SINGBOX_CONF" >> "$SINGBOX_LOG" 2>&1 &
                    ;;
            esac
            ;;
    esac
    launched_pid="$!"
    printf '%s\n' "$launched_pid" > "$SINGBOX_PID_FILE"

    sleep 2
    # 保留 sing-box 已打开的日志 inode，避免 rename 后进程继续写入不可见
    # 的 unlinked 文件；后续 watchdog 也会用同样的 in-place trim。
    mb_trim_log_file "$SINGBOX_LOG" "$SINGBOX_LOG_MAX_BYTES" >/dev/null 2>&1 || true

    # 验证是否成功驻留后台
    if process_matches_path "$launched_pid" "$SINGBOX_BIN" || is_process_path_running "$SINGBOX_BIN"; then
        if ! process_matches_path "$launched_pid" "$SINGBOX_BIN"; then
            actual_pid="$(find_process_pids_by_path "$SINGBOX_BIN" | awk 'NR == 1 { print; exit }')"
            [ -n "$actual_pid" ] && printf '%s\n' "$actual_pid" > "$SINGBOX_PID_FILE"
        fi
        print_success "🎉 sing-box 已经在后台稳稳垂钓！"
        print_normal "📝 实时日志已挂载至：$SINGBOX_LOG"

        # setup lan tproxy
        setup_lan_tproxy

        # setup oneself redirect

        if [ "$MB_ENABLE_ONESELF_PROXY" -eq 1 ]; then
            setup_oneself_redirect
        else
            print_warning "🔍 未启用路由器自身代理，跳过自身流量重定向设置。"
        fi

    else
        rm -f "$SINGBOX_PID_FILE"
        print_error "❌ 启动失败！请检查 $SINGBOX_LOG 查看具体报错原因。"
        return 1
    fi

    return 0
}

#=========================================
# 停止 sing-box 服务
#=========================================
stop_singbox()
{
    print_line "stopping singbox"
    local SINGBOX_BIN="${CUR_DIR}/bin/sing-box"
    local SINGBOX_PID_FILE="${MB_SINGBOX_PID_FILE:-/tmp/merlin-box-singbox.pid}"

    if stop_owned_process "$SINGBOX_PID_FILE" "$SINGBOX_BIN" "sing-box"; then
        print_success "✅ sing-box 已成功停止。"
    else
        print_normal "🔍 未发现 merlin-box 自己的 sing-box 实例，无需停止。"
    fi

    rm -f "$SINGBOX_PID_FILE"
    return 0
}

#=========================================
# 启动 smartdns 服务
#=========================================
start_smartdns() {
    print_line "starting smartdns"
    # 相关路径
    local SMARTDNS_BIN="${CUR_DIR}/bin/smartdns"
    local SMARTDNS_CONF="${CUR_DIR}/conf/smartdns.conf"
    local SMARTDNS_LOG="${CUR_DIR}/logs/smartdns.log"
    local SMARTDNS_PID_FILE="${MB_SMARTDNS_PID_FILE:-/tmp/merlin-box-smartdns.pid}"
    local launched_pid actual_pid

    # smartdns.conf deliberately uses paths relative to the installation
    # directory (rule files and logs).  Make manual CLI starts behave like the
    # WebUI/boot hooks, which already set their working directory explicitly.
    if ! cd "$CUR_DIR"; then
        print_error "❌ 无法进入 merlin-box 目录：$CUR_DIR"
        return 1
    fi

    # 由于要运行在 53 端口接管 dnsmasq 的 53 端口，所以需要先处理下 dnsmasq。

    # 检查核心文件是否存在
    if [ ! -f "$SMARTDNS_BIN" ]; then
        print_error "❌ 错误：在当前目录未找到 smartdns 二进制执行文件！"
        return 1
    fi

    if [ ! -f "$SMARTDNS_CONF" ]; then
        print_error "❌ 错误：在当前目录未找到 smartdns.conf 配置文件！"
        return 1
    fi

    # 旧版升级可能还没有 GFW 规则文件；先创建空文件让 SmartDNS
    # 正常启动，用户可稍后通过“更新规则”加载完整列表。
    if [ ! -f "$MB_GFW_SITE_FILE" ]; then
        mkdir -p "${CUR_DIR}/res"
        : > "$MB_GFW_SITE_FILE"
        print_warning "⚠️ 未找到 GFW 域名列表，已创建空文件；请稍后更新规则。"
    fi

    # 只清理 merlin-box 自己的实例；其它插件的 smartdns 必须保持不动。
    stop_owned_process "$SMARTDNS_PID_FILE" "$SMARTDNS_BIN" "smartdns"
    if find_process_pids_by_basename smartdns | grep -q .; then
        print_error "❌ 检测到其它插件的 smartdns 进程，未接管 DNS 端口。"
        return 1
    fi

    if ! prepare_dnsmasq_postconf; then
        return 1
    fi

    print_normal "🔍 未发现其它 smartdns 实例。尝试停掉 dnsmasq。"
    service stop_dnsmasq >/dev/null 2>&1

    # 根据是否启用 IPv6 调整 smartdns 配置
    if [ "$MB_ENABLE_IPV6" = "1" ]; then
        sed -i 's/^[[:space:]]*force-AAAA-SOA.*/# force-AAAA-SOA yes/' "$SMARTDNS_CONF"
    else
        sed -i 's/^[[:space:]]*#*[[:space:]]*force-AAAA-SOA.*/force-AAAA-SOA yes/' "$SMARTDNS_CONF"
    fi

    # SmartDNS 的默认解析组需要跟随总体模式切换：大陆白名单模式的
    # 未命中域名使用国外 DNS，GFW 黑名单模式则使用中国 DNS，只有
    # gfwlist/黑名单域名走国外 DNS。这样 DNS 分流与透明代理策略保持一致。
    local runtime_mode="rule"
    if [ -f "${MB_RUNTIME_MODE_FILE}" ]; then
        runtime_mode="$(sed -n '1p' "${MB_RUNTIME_MODE_FILE}" 2>/dev/null)"
    fi
    if [ "$runtime_mode" = "gfw" ]; then
        sed -i 's|^[[:space:]]*domain-rules /./ -nameserver foreign[[:space:]]*$|domain-rules /./ -nameserver china|' "$SMARTDNS_CONF"
        print_normal "🔍 SmartDNS 使用 GFW 黑名单解析策略：未命中名单的域名优先使用大陆 DNS。"
    else
        sed -i 's|^[[:space:]]*domain-rules /./ -nameserver china[[:space:]]*$|domain-rules /./ -nameserver foreign|' "$SMARTDNS_CONF"
    fi

    # 防御性创建日志文件夹，防止 nonexistent directory 报错
    mkdir -p "${CUR_DIR}/logs"

    # 启动新的 smartdns 进程

    print_normal "🚀 正在后台启动 smartdns 实例..."

    max_retries=10
    retry_count=0
    success=0
    rm -f "$SMARTDNS_PID_FILE"

    while [ $retry_count -lt $max_retries ]; do
        retry_count=$((retry_count + 1))

        # 启动进程
        nohup "$SMARTDNS_BIN" -c "$SMARTDNS_CONF" -f > "$SMARTDNS_LOG" 2>&1 &
        launched_pid="$!"
        printf '%s\n' "$launched_pid" > "$SMARTDNS_PID_FILE"

        sleep 4

        # 检查进程是否存在
        if process_matches_path "$launched_pid" "$SMARTDNS_BIN" || is_process_path_running "$SMARTDNS_BIN"; then
            if ! process_matches_path "$launched_pid" "$SMARTDNS_BIN"; then
                actual_pid="$(find_process_pids_by_path "$SMARTDNS_BIN" | awk 'NR == 1 { print; exit }')"
                [ -n "$actual_pid" ] && printf '%s\n' "$actual_pid" > "$SMARTDNS_PID_FILE"
            fi
            success=1
            break
        fi

        rm -f "$SMARTDNS_PID_FILE"
        print_error "⚠️ 第 $retry_count 次尝试启动失败，4 秒后重试..."
    done

    # 验证最终运行状态
    if [ $success -eq 1 ]; then
        print_success "🎉 smartdns 已成功在后台挂载运行！（尝试了 $retry_count 次）"
        print_normal "📝 运行日志已重定向至：$SMARTDNS_LOG"

        # 拦截局域网 DNS 53 端口流量送入 smartdns
        setup_dns_hijack
        return 0
    else
        print_error "❌ 连续尝试 $max_retries 次均启动失败！请检查 $SMARTDNS_LOG 查看具体报错原因。"
        rm -f "$SMARTDNS_PID_FILE"
        restore_dnsmasq_postconf
        service restart_dnsmasq >/dev/null 2>&1
        return 1
    fi
}

#=========================================
# 停止 smartdns 服务
#=========================================
stop_smartdns() {
    print_line "stopping smartdns"
    local SMARTDNS_BIN="${CUR_DIR}/bin/smartdns"
    local SMARTDNS_PID_FILE="${MB_SMARTDNS_PID_FILE:-/tmp/merlin-box-smartdns.pid}"

    if stop_owned_process "$SMARTDNS_PID_FILE" "$SMARTDNS_BIN" "smartdns"; then
        print_success "✅ smartdns 已成功停止。"
    else
        print_normal "🔍 未发现 merlin-box 自己的 smartdns 实例，无需停止。"
    fi

    rm -f "$SMARTDNS_PID_FILE"
    restore_dnsmasq_postconf
    return 0
}

#=========================================
# 局域网 DNS 53 端口劫持
#=========================================
setup_dns_hijack()
{
    print_line "setting up lan dns hijack"

    # 1. 此时自定义链已由 reset_iptables 准备就绪且必为空，直接往里写入重定向规则
    iptables -t nat -A "$MB_DNS_CHAIN" -p udp --dport 53 -j REDIRECT --to-ports 53
    iptables -t nat -A "$MB_DNS_CHAIN" -p tcp --dport 53 -j REDIRECT --to-ports 53

    # 2. 防御性清理：先从 PREROUTING 主链中删掉可能已存在的相同引流规则，防止重复叠加
    iptables -t nat -D PREROUTING -i br0 -p udp --dport 53 -j "$MB_DNS_CHAIN" 2>/dev/null
    iptables -t nat -D PREROUTING -i br0 -p tcp --dport 53 -j "$MB_DNS_CHAIN" 2>/dev/null

    # 3. 在 PREROUTING 主链中正式挂载引流规则：只拦截从 br0 进来的 53 端口流量
    iptables -t nat -A PREROUTING -i br0 -p udp --dport 53 -j "$MB_DNS_CHAIN"
    iptables -t nat -A PREROUTING -i br0 -p tcp --dport 53 -j "$MB_DNS_CHAIN"

    #print_line "lan dns hijack setup complete"

    setup_dns_hijack_ipv6
}

# ==========================================
# 局域网 DNS 53 端口劫持 (IPv6 专属)
# ==========================================
setup_dns_hijack_ipv6()
{
    [ "$MB_ENABLE_IPV6" != "1" ] && return 0
    print_line "setting up lan dns v6 hijack"

    # 🌟 核心避坑：ip6tables 没有 REDIRECT 动作，必须用 DNAT 转发到本地回环地址 [::1]
    ip6tables -t nat -A "$MB_DNS_CHAIN_V6" -p udp --dport 53 -j DNAT --to-destination [::1]:53
    ip6tables -t nat -A "$MB_DNS_CHAIN_V6" -p tcp --dport 53 -j DNAT --to-destination [::1]:53

    # 主链去重与引流挂载
    ip6tables -t nat -D PREROUTING -i br0 -p udp --dport 53 -j "$MB_DNS_CHAIN_V6" 2>/dev/null
    ip6tables -t nat -D PREROUTING -i br0 -p tcp --dport 53 -j "$MB_DNS_CHAIN_V6" 2>/dev/null

    ip6tables -t nat -A PREROUTING -i br0 -p udp --dport 53 -j "$MB_DNS_CHAIN_V6"
    ip6tables -t nat -A PREROUTING -i br0 -p tcp --dport 53 -j "$MB_DNS_CHAIN_V6"

    #print_line "lan dns v6 hijack setup complete"
}

#=========================================
# 访问控制规则辅助（mode|source|ports|id）
#=========================================
access_rule_source_arg4() {
    local source="$1"
    if printf '%s' "$source" | grep -Eiq '^([0-9a-f]{2}:){5}[0-9a-f]{2}$'; then
        printf '%s' "-m mac --mac-source $source"
    else
        printf '%s' "-s $source"
    fi
}

access_rule_source_arg6() {
    local source="$1"
    if printf '%s' "$source" | grep -Eiq '^([0-9a-f]{2}:){5}[0-9a-f]{2}$'; then
        printf '%s' "-m mac --mac-source $source"
    else
        printf '%s' "-s $source"
    fi
}

# 访问控制规则由 Go API 校验后写入；shell 再做形状检查，避免损坏文件被当作参数。
apply_access_rules4() {
    [ -f "${MB_ACCESS_RULE_FILE}" ] || return 0
    local mode source ports id source_arg port_arg
    while IFS='|' read -r mode source ports id; do
        case "$mode" in direct|proxy) ;; *) continue ;; esac
        [ -n "$source" ] || continue
        if ! printf '%s' "$source" | grep -Eiq '^([0-9a-f]{2}:){5}[0-9a-f]{2}$|^[0-9.]+(/[0-9]+)?$'; then
            continue
        fi
        case "$ports" in
            all|'') port_arg="" ;;
            *[!0-9,]*) continue ;;
            *) port_arg="-m multiport --dports $ports" ;;
        esac
        source_arg="$(access_rule_source_arg4 "$source")"
        if [ "$mode" = "direct" ]; then
            if [ -z "$port_arg" ]; then
                # shellcheck disable=SC2086
                iptables -t mangle -A "$MB_PROXY_CHAIN" $source_arg -j RETURN
            else
                # multiport 需要明确协议，分别覆盖 TCP/UDP。
                # shellcheck disable=SC2086
                iptables -t mangle -A "$MB_PROXY_CHAIN" $source_arg -p tcp $port_arg -j RETURN
                if [ "$MB_ENABLE_UDP" = "1" ]; then
                    # shellcheck disable=SC2086
                    iptables -t mangle -A "$MB_PROXY_CHAIN" $source_arg -p udp $port_arg -j RETURN
                fi
            fi
        else
            # shellcheck disable=SC2086
            iptables -t mangle -A "$MB_PROXY_CHAIN" $source_arg $port_arg -p tcp -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
            if [ "$MB_ENABLE_UDP" = "1" ]; then
                # shellcheck disable=SC2086
                iptables -t mangle -A "$MB_PROXY_CHAIN" $source_arg $port_arg -p udp -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
            fi
        fi
    done < "${MB_ACCESS_RULE_FILE}"
}

apply_access_rules6() {
    [ -f "${MB_ACCESS_RULE_FILE}" ] || return 0
    local mode source ports id source_arg port_arg
    while IFS='|' read -r mode source ports id; do
        case "$mode" in direct|proxy) ;; *) continue ;; esac
        [ -n "$source" ] || continue
        if ! printf '%s' "$source" | grep -Eiq '^([0-9a-f]{2}:){5}[0-9a-f]{2}$|^[0-9a-f:]+(/[0-9]+)?$'; then
            continue
        fi
        case "$ports" in
            all|'') port_arg="" ;;
            *[!0-9,]*) continue ;;
            *) port_arg="-m multiport --dports $ports" ;;
        esac
        source_arg="$(access_rule_source_arg6 "$source")"
        if [ "$mode" = "direct" ]; then
            if [ -z "$port_arg" ]; then
                # shellcheck disable=SC2086
                ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" $source_arg -j RETURN
            else
                # shellcheck disable=SC2086
                ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" $source_arg -p tcp $port_arg -j RETURN
                if [ "$MB_ENABLE_UDP" = "1" ]; then
                    # shellcheck disable=SC2086
                    ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" $source_arg -p udp $port_arg -j RETURN
                fi
            fi
        else
            # shellcheck disable=SC2086
            ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" $source_arg $port_arg -p tcp -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
            if [ "$MB_ENABLE_UDP" = "1" ]; then
                # shellcheck disable=SC2086
                ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" $source_arg $port_arg -p udp -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
            fi
        fi
    done < "${MB_ACCESS_RULE_FILE}"
}

# IPv4 TCP REDIRECT 回退下的访问控制规则。MTK 官改固件常见的
# /proc/net/ip_tables_targets 不含 TPROXY，但 nat/REDIRECT 可用；这与
# fancyss 的 MTK 实现一致。UDP 不在这里引流，start 会明确关闭 UDP
# 透明代理，避免把不能处理的 UDP 静默丢给错误端口。
apply_access_rules4_redirect() {
    [ -f "${MB_ACCESS_RULE_FILE}" ] || return 0
    local mode source ports id source_arg port_arg
    while IFS='|' read -r mode source ports id; do
        case "$mode" in direct|proxy) ;; *) continue ;; esac
        [ -n "$source" ] || continue
        if ! printf '%s' "$source" | grep -Eiq '^([0-9a-f]{2}:){5}[0-9a-f]{2}$|^[0-9.]+(/[0-9]+)?$'; then
            continue
        fi
        case "$ports" in
            all|'') port_arg="" ;;
            *[!0-9,]*) continue ;;
            *) port_arg="-m multiport --dports $ports" ;;
        esac
        source_arg="$(access_rule_source_arg4 "$source")"
        if [ "$mode" = "direct" ]; then
            # REDIRECT 只接管 TCP；显式直连规则只需在 nat 表 RETURN。
            if [ -z "$port_arg" ]; then
                # shellcheck disable=SC2086
                iptables -t nat -A "$MB_PROXY_CHAIN" $source_arg -p tcp -j RETURN
            else
                # shellcheck disable=SC2086
                iptables -t nat -A "$MB_PROXY_CHAIN" $source_arg -p tcp $port_arg -j RETURN
            fi
        else
            # shellcheck disable=SC2086
            iptables -t nat -A "$MB_PROXY_CHAIN" $source_arg -p tcp $port_arg -j REDIRECT --to-ports "$MB_REDIRECT_PORT"
        fi
    done < "${MB_ACCESS_RULE_FILE}"
}

# IPv6 仅在内核具备 TPROXY 时走原有实现；当前 TX-AX6000 会在 start
# 阶段把 IPv6 透明代理安全关闭，因此不向 ip6tables 写入半套规则。

# MTK 无 TPROXY 时的 LAN TCP 透明代理。规则顺序保持与 TPROXY 路径
# 一致：设备例外 → 私网直连 → IP 黑名单强制代理 → 中国/自定义白名单
# 直连 → 访问控制 → 默认策略。
# 尝试开启内核 conntrack 字节计数，便于流量监控展示单机实时速率与流量。
# 失败时静默忽略，绝不阻断代理启动。
enable_conntrack_accounting() {
    if [ -w /proc/sys/net/netfilter/nf_conntrack_acct ]; then
        printf '1\n' > /proc/sys/net/netfilter/nf_conntrack_acct 2>/dev/null || true
    elif which sysctl >/dev/null 2>&1; then
        sysctl -w net.netfilter.nf_conntrack_acct=1 >/dev/null 2>&1 || true
    fi
}

setup_lan_redirect() {
    print_line "setting up lan tcp redirect fallback"
    enable_conntrack_accounting

    local access_default_mode="proxy"
    if [ -f "${MB_ACCESS_DEFAULT_MODE_FILE}" ]; then
      access_default_mode="$(sed -n '1p' "${MB_ACCESS_DEFAULT_MODE_FILE}" 2>/dev/null)"
    fi
    local runtime_mode="rule"
    if [ -f "${MB_RUNTIME_MODE_FILE}" ]; then
      runtime_mode="$(sed -n '1p' "${MB_RUNTIME_MODE_FILE}" 2>/dev/null)"
    fi
    case "$runtime_mode" in
      rule|gfw|global|direct) ;;
      *) runtime_mode="rule" ;;
    esac

    # nat 表中的同名链由 reset_iptables 创建；此处只写 TCP 规则。
    if [ "$runtime_mode" = "rule" ] || [ "$runtime_mode" = "gfw" ]; then
      if file_has_rule_entries "$MB_MAC_BLACKLIST_FILE"; then
        iptables -t nat -A "$MB_PROXY_CHAIN" -m set --match-set "$MB_MAC_BLACKLIST_NAME" src -j RETURN
      fi
      if file_has_rule_entries "$MB_MAC_WHITELIST_FILE"; then
        iptables -t nat -A "$MB_PROXY_CHAIN" -m set ! --match-set "$MB_MAC_WHITELIST_NAME" src -j RETURN
      fi
    fi

    # 局域网互访放行
    iptables -t nat -A "$MB_PROXY_CHAIN" -d 192.168.0.0/16 -j RETURN
    iptables -t nat -A "$MB_PROXY_CHAIN" -d 172.16.0.0/12 -j RETURN
    iptables -t nat -A "$MB_PROXY_CHAIN" -d 10.0.0.0/8 -j RETURN

    if [ "$runtime_mode" = "direct" ]; then
        iptables -t nat -A "$MB_PROXY_CHAIN" -j RETURN
        print_normal "🔍 总体运行模式为全局直连，不接管局域网 TCP 流量。"
    elif [ "$runtime_mode" = "gfw" ]; then
        # 用户自定义域名直连白名单优先于 GFW/代理黑名单。
        iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME" dst -j RETURN
        iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT"
        iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_SSID_NAME" dst -j RETURN
        iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_GFW_NAME" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT"
        iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_NAME" dst -j RETURN
        apply_access_rules4_redirect
        iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -j RETURN
        print_normal "🔍 总体运行模式为 GFW 黑名单，GFW/黑名单及显式代理规则使用 TCP REDIRECT，其余直连。"
    else
        if [ "$runtime_mode" = "rule" ]; then
            # 用户自定义域名直连白名单优先于代理黑名单。
            iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME" dst -j RETURN
            iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT"
            iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_SSID_NAME" dst -j RETURN
            iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_NAME" dst -j RETURN
            apply_access_rules4_redirect
            if [ "$access_default_mode" = "direct" ]; then
                iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -j RETURN
                print_normal "🔍 访问控制默认模式为直连，仅显式 proxy 规则进入 TCP REDIRECT。"
            else
                iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -j REDIRECT --to-ports "$MB_REDIRECT_PORT"
                print_normal "🔍 规则分流使用 TCP REDIRECT，未命中规则的默认策略为代理。"
            fi
        else
            # global
            iptables -t nat -A "$MB_PROXY_CHAIN" -p tcp -j REDIRECT --to-ports "$MB_REDIRECT_PORT"
            print_normal "🔍 总体运行模式为全局代理，LAN TCP 全部进入 REDIRECT。"
        fi
    fi

    # 排除 DNS TCP 53；DNS 劫持链会在 start_smartdns 中随后挂载。
    iptables -t nat -D PREROUTING -i br0 -p tcp --dport 53 -j RETURN 2>/dev/null
    iptables -t nat -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN" 2>/dev/null
    iptables -t nat -A PREROUTING -i br0 -p tcp --dport 53 -j RETURN
    iptables -t nat -A PREROUTING -i br0 -j "$MB_PROXY_CHAIN"

    # 没有 TPROXY 时 UDP 无法透明代理。沿用 fancyss 的安全策略：
    # 默认关闭 LAN QUIC，使浏览器回退到 TCP；保留私网、设备例外和
    # 全局直连的 RETURN，避免误伤局域网访问。
    iptables -t mangle -F "$MB_PROXY_CHAIN" 2>/dev/null
    if [ "$runtime_mode" = "rule" ] || [ "$runtime_mode" = "gfw" ]; then
        if file_has_rule_entries "$MB_MAC_BLACKLIST_FILE"; then
            iptables -t mangle -A "$MB_PROXY_CHAIN" -m set --match-set "$MB_MAC_BLACKLIST_NAME" src -j RETURN
        fi
        if file_has_rule_entries "$MB_MAC_WHITELIST_FILE"; then
            iptables -t mangle -A "$MB_PROXY_CHAIN" -m set ! --match-set "$MB_MAC_WHITELIST_NAME" src -j RETURN
        fi
    fi
    iptables -t mangle -A "$MB_PROXY_CHAIN" -d 192.168.0.0/16 -j RETURN
    iptables -t mangle -A "$MB_PROXY_CHAIN" -d 172.16.0.0/12 -j RETURN
    iptables -t mangle -A "$MB_PROXY_CHAIN" -d 10.0.0.0/8 -j RETURN
    if [ "$runtime_mode" = "direct" ] || [ "$MB_DISABLE_QUIC_FROM_LAN" != "1" ]; then
        iptables -t mangle -A "$MB_PROXY_CHAIN" -j RETURN
    else
        iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp --dport 443 -j DROP
        iptables -t mangle -A "$MB_PROXY_CHAIN" -j RETURN
    fi
    iptables -t mangle -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN" 2>/dev/null
    iptables -t mangle -A PREROUTING -i br0 -j "$MB_PROXY_CHAIN"

    if [ "$MB_ENABLE_IPV6" = "1" ] && [ "${MB_IPV6_TPROXY_AVAILABLE:-0}" = "1" ]; then
        setup_lan_tproxy_ipv6
    fi
}

#=========================================
# 局域网常规流量 TPROXY 透明代理封装
#=========================================
setup_lan_tproxy()
{
    if [ "${MB_TPROXY_AVAILABLE:-1}" != "1" ]; then
        setup_lan_redirect
        return $?
    fi
    print_line "setting up lan tproxy and quic block"
    enable_conntrack_accounting

    local access_default_mode="proxy"
    if [ -f "${MB_ACCESS_DEFAULT_MODE_FILE}" ]; then
      access_default_mode="$(sed -n '1p' "${MB_ACCESS_DEFAULT_MODE_FILE}" 2>/dev/null)"
    fi
    local runtime_mode="rule"
    if [ -f "${MB_RUNTIME_MODE_FILE}" ]; then
      runtime_mode="$(sed -n '1p' "${MB_RUNTIME_MODE_FILE}" 2>/dev/null)"
    fi
    case "$runtime_mode" in
      rule|gfw|global|direct) ;;
      *) runtime_mode="rule" ;;
    esac

    if [ "$runtime_mode" = "rule" ] || [ "$runtime_mode" = "gfw" ]; then
      # 0 匹配 MAC 黑名单集合的流量直接 RETURN（不被代理）
      if file_has_rule_entries "$MB_MAC_BLACKLIST_FILE"; then
        iptables -t mangle -A "$MB_PROXY_CHAIN" -m set --match-set "$MB_MAC_BLACKLIST_NAME" src -j RETURN
      fi
      # 0 匹配 MAC 白名单集合的流量，不在白名单中的设备流量直接 RETURN（不被代理）
      if file_has_rule_entries "$MB_MAC_WHITELIST_FILE"; then
        iptables -t mangle -A "$MB_PROXY_CHAIN" -m set ! --match-set "$MB_MAC_WHITELIST_NAME" src -j RETURN
      fi
    fi

    # 1. 局域网互访放行
    iptables -t mangle -A "$MB_PROXY_CHAIN" -d 192.168.0.0/16 -j RETURN
    iptables -t mangle -A "$MB_PROXY_CHAIN" -d 172.16.0.0/12 -j RETURN
    iptables -t mangle -A "$MB_PROXY_CHAIN" -d 10.0.0.0/8 -j RETURN

    if [ "$runtime_mode" = "direct" ]; then
        iptables -t mangle -A "$MB_PROXY_CHAIN" -j RETURN
        print_normal "🔍 总体运行模式为全局直连，不接管局域网代理流量。"
        setup_lan_tproxy_ipv6
        return 0
    fi

    if [ "$runtime_mode" = "gfw" ]; then
      # GFW 黑名单模式：GFW/自定义黑名单强制代理；大陆地址和显式
      # 白名单直连；其余流量直连。GFW 集合由 SmartDNS 查询结果填充。
      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME" dst -j RETURN
      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_SSID_NAME" dst -j RETURN
      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_GFW_NAME" dst -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
      if [ "$MB_ENABLE_UDP" = "1" ]; then
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_CUSTOM_NAME" dst -j RETURN
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_SSID_NAME" dst -j RETURN
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_GFW_NAME" dst -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
      fi

      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_NAME" dst -j RETURN
      if [ "$MB_ENABLE_UDP" = "1" ]; then
        iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_NAME" dst -j RETURN
      fi

      # 对未命中 GFW/黑名单集合的流量，访问控制中的显式规则仍可
      # 针对设备/IP/CIDR/端口覆盖默认直连。
      apply_access_rules4

      # 当前节点默认关闭 UDP 代理时，只拦截命中代理集合的 QUIC，
      # 避免把普通直连网站的 UDP 443 一并丢弃。
      if [ "$MB_DISABLE_QUIC_FROM_LAN" = "1" ] && [ "$MB_ENABLE_UDP" != "1" ]; then
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp --dport 443 -m set --match-set "$MB_IPSET_GFW_NAME" dst -j DROP
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp --dport 443 -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j DROP
      fi

      # GFW 分支提前返回前必须挂载 LAN 入口；否则自定义链虽已生成，
      # 局域网数据包不会真正经过它。
      iptables -t mangle -D PREROUTING -i br0 -p tcp --dport 53 -j RETURN 2>/dev/null
      iptables -t mangle -D PREROUTING -i br0 -p udp --dport 53 -j RETURN 2>/dev/null
      iptables -t mangle -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN" 2>/dev/null
      iptables -t mangle -A PREROUTING -i br0 -p tcp --dport 53 -j RETURN
      if [ "$MB_ENABLE_UDP" = "1" ]; then
        iptables -t mangle -A PREROUTING -i br0 -p udp --dport 53 -j RETURN
      fi
      iptables -t mangle -A PREROUTING -i br0 -j "$MB_PROXY_CHAIN"
      iptables -t mangle -A "$MB_PROXY_CHAIN" -j RETURN
      print_normal "🔍 总体运行模式为 GFW 黑名单，仅 GFW/黑名单及显式代理规则接管，其余流量直连。"
      setup_lan_tproxy_ipv6
      return 0
    fi

    if [ "$runtime_mode" = "rule" ]; then
      # 2. 自定义域名直连集合已在前面 RETURN；普通 IP 黑名单仍强制走代理
      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME" dst -j RETURN
      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_SSID_NAME" dst -j RETURN
      # UDP 支持
      if [ "$MB_ENABLE_UDP" = "1" ]; then
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_CUSTOM_NAME" dst -j RETURN
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
          iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_SSID_NAME" dst -j RETURN
      fi

      # 2. 匹配 IPSET 白名单集合的 TCP 流量直接 RETURN（直连放行）
      iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -m set --match-set "$MB_IPSET_NAME" dst -j RETURN
      # UDP 支持
      if [ "$MB_ENABLE_UDP" = "1" ]; then
        iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -m set --match-set "$MB_IPSET_NAME" dst -j RETURN
      fi

      # 访问控制例外放在 IP 黑/白名单之后：黑名单强制代理、白名单直连的优先级更高。
      apply_access_rules4

      if [ "$access_default_mode" = "direct" ]; then
          iptables -t mangle -A "$MB_PROXY_CHAIN" -j RETURN
          print_normal "🔍 访问控制默认模式为直连，仅显式 proxy 规则进入代理。"
          setup_lan_tproxy_ipv6
          return 0
      fi
    fi

    if [ "$runtime_mode" = "global" ]; then
      print_normal "🔍 总体运行模式为全局代理，跳过大陆 IP/设备例外放行。"
    fi

    # 3. 仅在开关开启时屏蔽局域网的 QUIC (UDP 443)
    if [ "$MB_DISABLE_QUIC_FROM_LAN" = "1" ]; then
        iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp --dport 443 -j DROP
    fi

    # 4. 剩余流量全部送入 TPROXY，使用全局变量端口和打标值
    iptables -t mangle -A "$MB_PROXY_CHAIN" -p tcp -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
    # UDP 支持
    if [ "$MB_ENABLE_UDP" = "1" ]; then
        iptables -t mangle -A "$MB_PROXY_CHAIN" -p udp -j TPROXY --on-port "$MB_TPROXY_PORT" --tproxy-mark "$MB_FWMARK"
    fi

    # 5. 主链去重清理与排除 DNS 53 - 保持不变
    iptables -t mangle -D PREROUTING -i br0 -p tcp --dport 53 -j RETURN 2>/dev/null
    iptables -t mangle -D PREROUTING -i br0 -p udp --dport 53 -j RETURN 2>/dev/null
    iptables -t mangle -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN" 2>/dev/null
    #--
    iptables -t mangle -A PREROUTING -i br0 -p tcp --dport 53 -j RETURN
    #UDP 支持
    if [ "$MB_ENABLE_UDP" = "1" ]; then
        iptables -t mangle -A PREROUTING -i br0 -p udp --dport 53 -j RETURN
    fi
    iptables -t mangle -A PREROUTING -i br0 -j "$MB_PROXY_CHAIN"

    #print_line "lan tproxy setup complete"

    # 执行 IPv6 代理配置
    setup_lan_tproxy_ipv6
}

# ==========================================
# 局域网常规流量 TPROXY 透明代理封装 (IPv6 专属，仅 TCP)
# ==========================================
setup_lan_tproxy_ipv6()
{
    [ "$MB_ENABLE_IPV6" != "1" ] && return 0
    print_line "setting up lan tproxy v6 and quic block"

    local access_default_mode="proxy"
    if [ -f "${MB_ACCESS_DEFAULT_MODE_FILE}" ]; then
      access_default_mode="$(sed -n '1p' "${MB_ACCESS_DEFAULT_MODE_FILE}" 2>/dev/null)"
    fi
    local runtime_mode="rule"
    if [ -f "${MB_RUNTIME_MODE_FILE}" ]; then
      runtime_mode="$(sed -n '1p' "${MB_RUNTIME_MODE_FILE}" 2>/dev/null)"
    fi
    case "$runtime_mode" in
      rule|gfw|global|direct) ;;
      *) runtime_mode="rule" ;;
    esac

    if [ "$runtime_mode" = "rule" ] || [ "$runtime_mode" = "gfw" ]; then
      # 0 匹配 MAC 黑名单集合的流量直接 RETURN（不被代理）
      if file_has_rule_entries "$MB_MAC_BLACKLIST_FILE"; then
        ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -m set --match-set "$MB_MAC_BLACKLIST_NAME" src -j RETURN
      fi
      # 0 匹配 MAC 白名单集合的流量，不在白名单中的设备流量直接 RETURN（不被代理）
      if file_has_rule_entries "$MB_MAC_WHITELIST_FILE"; then
        ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -m set ! --match-set "$MB_MAC_WHITELIST_NAME" src -j RETURN
      fi
    fi

    # 1. 局域网本地特殊 v6 网段直连放行（必须放行 fe80::/10 链路本地地址和私有本地地址）
    ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -d ::1/128 -j RETURN
    ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -d fe80::/10 -j RETURN
    ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -d fc00::/7 -j RETURN

    if [ "$runtime_mode" = "direct" ]; then
        ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -j RETURN
        print_normal "🔍 总体运行模式为全局直连，不接管 IPv6 局域网代理流量。"
        return 0
    fi

    if [ "$runtime_mode" = "gfw" ]; then
      # GFW 黑名单模式的 IPv6 对应实现：GFW/自定义黑名单代理，
      # 大陆地址直连，其余 IPv6 直连。
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME_V6" dst -j RETURN
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME_V6" dst -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_SSID_NAME_V6" dst -j RETURN
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_GFW_NAME_V6" dst -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
      if [ "$MB_ENABLE_UDP" = "1" ]; then
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_CUSTOM_NAME_V6" dst -j RETURN
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_BLACKLIST_NAME_V6" dst -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_SSID_NAME_V6" dst -j RETURN
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_GFW_NAME_V6" dst -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
      fi

      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_NAME_V6" dst -j RETURN
      if [ "$MB_ENABLE_UDP" = "1" ]; then
        ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_NAME_V6" dst -j RETURN
      fi

      apply_access_rules6
      if [ "$MB_DISABLE_QUIC_FROM_LAN" = "1" ] && [ "$MB_ENABLE_UDP" != "1" ]; then
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp --dport 443 -m set --match-set "$MB_IPSET_GFW_NAME_V6" dst -j DROP
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp --dport 443 -m set --match-set "$MB_IPSET_BLACKLIST_NAME_V6" dst -j DROP
      fi
      ip6tables -t mangle -D PREROUTING -i br0 -p tcp --dport 53 -j RETURN 2>/dev/null
      ip6tables -t mangle -D PREROUTING -i br0 -p udp --dport 53 -j RETURN 2>/dev/null
      ip6tables -t mangle -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN_V6" 2>/dev/null
      ip6tables -t mangle -A PREROUTING -i br0 -p tcp --dport 53 -j RETURN
      if [ "$MB_ENABLE_UDP" = "1" ]; then
        ip6tables -t mangle -A PREROUTING -i br0 -p udp --dport 53 -j RETURN
      fi
      ip6tables -t mangle -A PREROUTING -i br0 -j "$MB_PROXY_CHAIN_V6"
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -j RETURN
      print_normal "🔍 IPv6 总体运行模式为 GFW 黑名单，其余流量直连。"
      return 0
    fi

    if [ "$runtime_mode" = "rule" ]; then
      # 2. 自定义域名直连集合已在前面 RETURN；普通 IPv6 黑名单仍强制走代理
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME_V6" dst -j RETURN
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME_V6" dst -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_SSID_NAME_V6" dst -j RETURN
      # UDP 支持
      if [ "$MB_ENABLE_UDP" = "1" ]; then
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_CUSTOM_NAME_V6" dst -j RETURN
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_BLACKLIST_NAME_V6" dst -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_SSID_NAME_V6" dst -j RETURN
      fi

      # 2. 匹配 IPSET 大陆 IPv6 白名单网段直接直连放行
      ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_NAME_V6" dst -j RETURN
      # UDP 支持
      if [ "$MB_ENABLE_UDP" = "1" ]; then
        ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -m set --match-set "$MB_IPSET_NAME_V6" dst -j RETURN
      fi

      apply_access_rules6

      if [ "$access_default_mode" = "direct" ]; then
          ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -j RETURN
          print_normal "🔍 IPv6 访问控制默认模式为直连，仅显式 proxy 规则进入代理。"
          return 0
      fi
    else
      print_normal "🔍 IPv6 总体运行模式为全局代理，跳过大陆 IP/设备例外放行。"
    fi

    # 3. 仅在开关开启时屏蔽局域网的 v6 QUIC (UDP 443)
    if [ "$MB_DISABLE_QUIC_FROM_LAN" = "1" ]; then
        ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp --dport 443 -j DROP
    fi

    # 4. 剩余 TCP 流量全部送入 TPROXY 本地端口
    ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p tcp -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
    # UDP 支持
    if [ "$MB_ENABLE_UDP" = "1" ]; then
        ip6tables -t mangle -A "$MB_PROXY_CHAIN_V6" -p udp -j TPROXY --on-port "$MB_TPROXY_PORT_V6" --tproxy-mark "$MB_FWMARK"
    fi

    # 5. 主链去重清理与排除 TCP DNS 53
    ip6tables -t mangle -D PREROUTING -i br0 -p tcp --dport 53 -j RETURN 2>/dev/null
    ip6tables -t mangle -D PREROUTING -i br0 -p udp --dport 53 -j RETURN 2>/dev/null
    ip6tables -t mangle -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN_V6" 2>/dev/null
    #--
    ip6tables -t mangle -A PREROUTING -i br0 -p tcp --dport 53 -j RETURN
    # UDP 支持
    if [ "$MB_ENABLE_UDP" = "1" ]; then
        ip6tables -t mangle -A PREROUTING -i br0 -p udp --dport 53 -j RETURN
    fi
    ip6tables -t mangle -A PREROUTING -i br0 -j "$MB_PROXY_CHAIN_V6"

    #print_line "lan tproxy v6 setup complete"
}

# ==========================================
# 初始化与重置 IPv4 防火墙及策略路由
# ==========================================
reset_iptables()
{
    print_line "resetting IPv4 iptables and routing rules"

    # ----------------------------------------------------------
    # 1. 重置自定义链
    #    先清空链内容，解除对 ipset 的引用；
    #    再删除并重新创建链，确保链处于干净状态。
    # ----------------------------------------------------------

    # DNS 重定向链（nat）
    iptables -t nat -F "$MB_DNS_CHAIN" 2>/dev/null
    iptables -t nat -X "$MB_DNS_CHAIN" 2>/dev/null
    if ! iptables -t nat -L "$MB_DNS_CHAIN" >/dev/null 2>&1; then
        iptables -t nat -N "$MB_DNS_CHAIN" 2>/dev/null
    fi

    # 局域网代理链（mangle）
    iptables -t mangle -F "$MB_PROXY_CHAIN" 2>/dev/null
    iptables -t mangle -X "$MB_PROXY_CHAIN" 2>/dev/null
    if ! iptables -t mangle -L "$MB_PROXY_CHAIN" >/dev/null 2>&1; then
        iptables -t mangle -N "$MB_PROXY_CHAIN" 2>/dev/null
    fi

    # MTK 无 TPROXY 时，LAN TCP 透明代理使用 nat/REDIRECT。即使当前
    # 平台支持 TPROXY，也预先创建同名 nat 链，便于切换和清理时保持
    # 两条路径对称。
    iptables -t nat -F "$MB_PROXY_CHAIN" 2>/dev/null
    iptables -t nat -X "$MB_PROXY_CHAIN" 2>/dev/null
    if ! iptables -t nat -L "$MB_PROXY_CHAIN" >/dev/null 2>&1; then
        iptables -t nat -N "$MB_PROXY_CHAIN" 2>/dev/null
    fi

    # 路由器自身代理链
    iptables -t nat -F "$MB_ONESELF_CHAIN" 2>/dev/null
    iptables -t nat -X "$MB_ONESELF_CHAIN" 2>/dev/null
    if ! iptables -t nat -L "$MB_ONESELF_CHAIN" >/dev/null 2>&1; then
        iptables -t nat -N "$MB_ONESELF_CHAIN"
    fi

    # ----------------------------------------------------------
    # 2. 重建 IPSET 白名单
    # ----------------------------------------------------------
    print_normal "⏳ 正在加载 IPv4 白名单 IPSET..."

    ipset destroy "$MB_IPSET_NAME" 2>/dev/null
    ipset create "$MB_IPSET_NAME" hash:net

    # 用户自定义域名直连白名单由 SmartDNS 动态填充，单独建集合，
    # 使它可以在代理黑名单之前 RETURN，而不改变现有大陆 IP 集合语义。
    ipset destroy "$MB_IPSET_CUSTOM_NAME" 2>/dev/null
    ipset create "$MB_IPSET_CUSTOM_NAME" hash:net
    ipset destroy "$MB_IPSET_SSID_NAME" 2>/dev/null
    ipset create "$MB_IPSET_SSID_NAME" hash:net

    # 中国 IP 段
    if [ -f "$MB_CHN_IP4_FILE" ]; then
        dos2unix "$MB_CHN_IP4_FILE" 2>/dev/null
        (
            echo "create $MB_IPSET_NAME hash:net -exist"
            awk '
                /^[[:space:]]*$/ { next }          # 空行
                /^[[:space:]]*#/ { next }          # 注释
                {print "add '"$MB_IPSET_NAME"' " $1}
            ' "$MB_CHN_IP4_FILE"
        ) | ipset restore 2>/dev/null
        print_success "✅ 已加载中国 IPv4 白名单。"
    else
        print_warning "⚠️ 未找到中国 IPv4 白名单文件：$MB_CHN_IP4_FILE"
    fi

    # SS-ID 官方国内 IPv4 路由表作为额外直连集合导入。
    # 与现有中国网段共享白名单 IPSET；重复网段使用 -exist 安全忽略。
    if [ -f "$MB_SSID_CHN_IP4_FILE" ]; then
        dos2unix "$MB_SSID_CHN_IP4_FILE" 2>/dev/null
        awk '
            /^[[:space:]]*$/ { next }
            /^[[:space:]]*#/ { next }
            {print "add '"$MB_IPSET_NAME"' " $1 " -exist"}
        ' "$MB_SSID_CHN_IP4_FILE" | ipset restore 2>/dev/null
        print_success "✅ 已加载 SS-ID 国内 IPv4 白名单。"
    fi

    # 用户自定义白名单
    if [ -f "$MB_IP4_WHITELIST_FILE" ]; then
        dos2unix "$MB_IP4_WHITELIST_FILE" 2>/dev/null
        (
            echo "create $MB_IPSET_NAME hash:net -exist"
            awk '
                /^[[:space:]]*$/ { next }          # 空行
                /^[[:space:]]*#/ { next }          # 注释
                {print "add '"$MB_IPSET_NAME"' " $1}
            ' "$MB_IP4_WHITELIST_FILE"
        ) | ipset restore 2>/dev/null
        print_success "✅ 已加载自定义 IPv4 白名单。"
    else
        print_warning "⚠️ 未找到自定义 IPv4 白名单文件：$MB_IP4_WHITELIST_FILE"
    fi

    # ----------------------------------------------------------
    # 2.5 重建 IPSET 黑名单
    # ----------------------------------------------------------
    print_normal "⏳ 正在加载 IPv4 黑名单 IPSET..."

    ipset destroy "$MB_IPSET_BLACKLIST_NAME" 2>/dev/null
    ipset create "$MB_IPSET_BLACKLIST_NAME" hash:net

    # 用户自定义黑名单
    if [ -f "$MB_IP4_BLACKLIST_FILE" ]; then
        dos2unix "$MB_IP4_BLACKLIST_FILE" 2>/dev/null
        (
            echo "create $MB_IPSET_BLACKLIST_NAME hash:net -exist"
            awk '
                /^[[:space:]]*$/ { next }          # 空行
                /^[[:space:]]*#/ { next }          # 注释
                {print "add '"$MB_IPSET_BLACKLIST_NAME"' " $1}
            ' "$MB_IP4_BLACKLIST_FILE"
        ) | ipset restore 2>/dev/null
        print_success "✅ 已加载自定义 IPv4 黑名单。"
    else
        print_warning "⚠️ 未找到自定义 IPv4 黑名单文件：$MB_IP4_BLACKLIST_FILE"
    fi

    # ----------------------------------------------------------
    # 2.6 重建 GFW 域名解析地址集合（由 SmartDNS 动态填充）
    # ----------------------------------------------------------
    ipset destroy "$MB_IPSET_GFW_NAME" 2>/dev/null
    ipset create "$MB_IPSET_GFW_NAME" hash:net

    # ----------------------------------------------------------
    # 3. 设备黑名单（MAC 地址），这些设备不会被代理。
    # ----------------------------------------------------------

    # 先清掉上一次运行留下的集合；注释/空白文件不应继续沿用旧规则。
    ipset destroy "$MB_MAC_BLACKLIST_NAME" 2>/dev/null

    if file_has_rule_entries "$MB_MAC_BLACKLIST_FILE"; then
        print_normal "⏳ 正在加载设备 MAC 黑名单..."
        ipset destroy "$MB_MAC_BLACKLIST_NAME" 2>/dev/null
        ipset create "$MB_MAC_BLACKLIST_NAME" hash:mac 2>/dev/null

        dos2unix "$MB_MAC_BLACKLIST_FILE" 2>/dev/null
        (
            echo "create $MB_MAC_BLACKLIST_NAME hash:mac -exist"
            awk '
                /^[[:space:]]*$/ { next }          # 空行
                /^[[:space:]]*#/ { next }          # 注释
                {print "add '"$MB_MAC_BLACKLIST_NAME"' " $1}
            ' "$MB_MAC_BLACKLIST_FILE"
        ) | ipset restore 2>/dev/null
        print_success "✅ 已加载设备 MAC 黑名单。黑名单中的设备不会被代理。"
    else
        print_normal "🔍 设备 MAC 黑名单为空，跳过。"
    fi

    # ----------------------------------------------------------
    # 4. 设备白名单（MAC 地址），只有这些设备会被代理。
    # ----------------------------------------------------------
    ipset destroy "$MB_MAC_WHITELIST_NAME" 2>/dev/null
    if file_has_rule_entries "$MB_MAC_WHITELIST_FILE"; then
        print_normal "⏳ 正在加载设备 MAC 白名单..."
        ipset destroy "$MB_MAC_WHITELIST_NAME" 2>/dev/null
        ipset create "$MB_MAC_WHITELIST_NAME" hash:mac 2>/dev/null

        dos2unix "$MB_MAC_WHITELIST_FILE" 2>/dev/null
        (
            echo "create $MB_MAC_WHITELIST_NAME hash:mac -exist"
            awk '
                /^[[:space:]]*$/ { next }          # 空行
                /^[[:space:]]*#/ { next }          # 注释
                {print "add '"$MB_MAC_WHITELIST_NAME"' " $1}
            ' "$MB_MAC_WHITELIST_FILE"
        ) | ipset restore 2>/dev/null
        print_success "✅ 已加载设备 MAC 白名单。仅白名单设备会被代理。"
    else
        print_normal "🔍 设备 MAC 白名单为空，跳过（不会限制任何设备）。"
    fi

    # ----------------------------------------------------------
    # 5. 重置策略路由
    # ----------------------------------------------------------
    while ip rule del fwmark "$MB_FWMARK" table "$MB_ROUTE_TABLE" 2>/dev/null; do
        :
    done

    ip route flush table "$MB_ROUTE_TABLE" 2>/dev/null

    ip rule add fwmark "$MB_FWMARK" table "$MB_ROUTE_TABLE"
    ip route add local default dev lo table "$MB_ROUTE_TABLE"

    # ----------------------------------------------------------
    # 5. 初始化 IPv6
    # ----------------------------------------------------------
    reset_iptables_ipv6
}

# ==========================================
# 初始化与重置 IPv6 防火墙及策略路由
# ==========================================
reset_iptables_ipv6()
{
    [ "$MB_ENABLE_IPV6" != "1" ] && return 0

    print_line "resetting IPv6 iptables and routing rules"

    # ----------------------------------------------------------
    # 1. 重置自定义链
    #    先清空链内容，解除对 ipset 的引用；
    #    再删除并重新创建链，确保链处于干净状态。
    # ----------------------------------------------------------

    # DNS 重定向链（nat）
    ip6tables -t nat -F "$MB_DNS_CHAIN_V6" 2>/dev/null
    ip6tables -t nat -X "$MB_DNS_CHAIN_V6" 2>/dev/null
    if ! ip6tables -t nat -L "$MB_DNS_CHAIN_V6" >/dev/null 2>&1; then
        ip6tables -t nat -N "$MB_DNS_CHAIN_V6" 2>/dev/null
    fi

    # 局域网代理链（mangle）
    ip6tables -t mangle -F "$MB_PROXY_CHAIN_V6" 2>/dev/null
    ip6tables -t mangle -X "$MB_PROXY_CHAIN_V6" 2>/dev/null
    if ! ip6tables -t mangle -L "$MB_PROXY_CHAIN_V6" >/dev/null 2>&1; then
        ip6tables -t mangle -N "$MB_PROXY_CHAIN_V6" 2>/dev/null
    fi

    # 路由器自身代理链
    ip6tables -t nat -F "$MB_ONESELF_CHAIN_V6" 2>/dev/null
    ip6tables -t nat -X "$MB_ONESELF_CHAIN_V6" 2>/dev/null
    if ! ip6tables -t nat -L "$MB_ONESELF_CHAIN_V6" >/dev/null 2>&1; then
        ip6tables -t nat -N "$MB_ONESELF_CHAIN_V6"
    fi

    # ----------------------------------------------------------
    # 2. 重建 IPv6 IPSET 白名单
    # ----------------------------------------------------------
    print_normal "⏳ 正在加载 IPv6 白名单 IPSET..."

    ipset destroy "$MB_IPSET_NAME_V6" 2>/dev/null
    ipset create "$MB_IPSET_NAME_V6" hash:net family inet6

    # 用户自定义域名直连白名单 IPv6 集合由 SmartDNS 动态填充。
    ipset destroy "$MB_IPSET_CUSTOM_NAME_V6" 2>/dev/null
    ipset create "$MB_IPSET_CUSTOM_NAME_V6" hash:net family inet6

    # 中国 IPv6 段
    if [ -f "$MB_CHN_IP6_FILE" ]; then
        dos2unix "$MB_CHN_IP6_FILE" 2>/dev/null
        (
            echo "create $MB_IPSET_NAME_V6 hash:net family inet6 -exist"
            awk '
                /^[[:space:]]*$/ { next }          # 空行
                /^[[:space:]]*#/ { next }          # 注释
                {print "add '"$MB_IPSET_NAME_V6"' " $1}
            ' "$MB_CHN_IP6_FILE"
        ) | ipset restore 2>/dev/null
        print_success "✅ 已加载中国 IPv6 白名单。"
    else
        print_warning "⚠️ 未找到中国 IPv6 白名单文件：$MB_CHN_IP6_FILE"
    fi

    # 用户自定义 IPv6 白名单
    if [ -f "$MB_IP6_WHITELIST_FILE" ]; then
        dos2unix "$MB_IP6_WHITELIST_FILE" 2>/dev/null
        (
            echo "create $MB_IPSET_NAME_V6 hash:net family inet6 -exist"
            awk '
                /^[[:space:]]*$/ { next }          # 空行
                /^[[:space:]]*#/ { next }          # 注释
                {print "add '"$MB_IPSET_NAME_V6"' " $1}
            ' "$MB_IP6_WHITELIST_FILE"
        ) | ipset restore 2>/dev/null
        print_success "✅ 已加载自定义 IPv6 白名单。"
    else
        print_warning "⚠️ 未找到自定义 IPv6 白名单文件：$MB_IP6_WHITELIST_FILE"
    fi

    # ----------------------------------------------------------
    # 2.5. 重建 IPv6 IPSET 黑名单
    # ----------------------------------------------------------
    print_normal "⏳ 正在加载 IPv6 黑名单 IPSET..."

    ipset destroy "$MB_IPSET_BLACKLIST_NAME_V6" 2>/dev/null
    ipset create "$MB_IPSET_BLACKLIST_NAME_V6" hash:net family inet6

    # 用户自定义 IPv6 黑名单
    if [ -f "$MB_IP6_BLACKLIST_FILE" ]; then
        dos2unix "$MB_IP6_BLACKLIST_FILE" 2>/dev/null
        (
            echo "create $MB_IPSET_BLACKLIST_NAME_V6 hash:net family inet6 -exist"
            awk '
                /^[[:space:]]*$/ { next }          # 空行
                /^[[:space:]]*#/ { next }          # 注释
                {print "add '"$MB_IPSET_BLACKLIST_NAME_V6"' " $1}
            ' "$MB_IP6_BLACKLIST_FILE"
        ) | ipset restore 2>/dev/null
        print_success "✅ 已加载自定义 IPv6 黑名单。"
    else
        print_warning "⚠️ 未找到自定义 IPv6 黑名单文件：$MB_IP6_BLACKLIST_FILE"
    fi

    # GFW IPv6 地址集合由 SmartDNS 按域名查询结果动态填充。
    ipset destroy "$MB_IPSET_GFW_NAME_V6" 2>/dev/null
    ipset create "$MB_IPSET_GFW_NAME_V6" hash:net family inet6
    ipset destroy "$MB_IPSET_SSID_NAME_V6" 2>/dev/null
    ipset create "$MB_IPSET_SSID_NAME_V6" hash:net family inet6

    # ----------------------------------------------------------
    # 3. 重置 IPv6 策略路由
    # ----------------------------------------------------------
    while ip -6 rule del fwmark "$MB_FWMARK" table "$MB_ROUTE_TABLE" 2>/dev/null; do
        :
    done

    ip -6 route flush table "$MB_ROUTE_TABLE" 2>/dev/null

    ip -6 rule add fwmark "$MB_FWMARK" table "$MB_ROUTE_TABLE"
    ip -6 route add local default dev lo table "$MB_ROUTE_TABLE"
}

# ==========================================
# 清理 IPv4 防火墙规则及策略路由
# ==========================================
clear_iptables()
{
    print_line "clear IPv4 iptables and routing rules"

    # ----------------------------------------------------------
    # 1. 删除主链中的跳转规则（Jump）
    #    防止自定义链仍被引用，导致无法删除。
    # ----------------------------------------------------------

    # DNS 重定向入口（nat）
    while iptables -t nat -D PREROUTING -i br0 -p udp --dport 53 -j "$MB_DNS_CHAIN" 2>/dev/null; do :; done
    while iptables -t nat -D PREROUTING -i br0 -p tcp --dport 53 -j "$MB_DNS_CHAIN" 2>/dev/null; do :; done

    # 局域网代理入口（mangle）
    while iptables -t mangle -D PREROUTING -i br0 -p tcp --dport 53 -j RETURN 2>/dev/null; do :; done
    while iptables -t mangle -D PREROUTING -i br0 -p udp --dport 53 -j RETURN 2>/dev/null; do :; done
    while iptables -t mangle -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN" 2>/dev/null; do :; done

    # TCP REDIRECT 回退入口（nat）。只删除 merlin-box 自己添加的精确规则，
    # 不影响固件或其它插件的 PREROUTING 规则。
    while iptables -t nat -D PREROUTING -i br0 -p tcp --dport 53 -j RETURN 2>/dev/null; do :; done
    while iptables -t nat -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN" 2>/dev/null; do :; done

    # 路由器自身代理入口（OUTPUT）
    while iptables -t nat -D OUTPUT -p tcp -j "$MB_ONESELF_CHAIN" 2>/dev/null; do :; done
    #while iptables -t nat -D OUTPUT -p udp -j "$MB_ONESELF_CHAIN" 2>/dev/null; do :; done

    # ----------------------------------------------------------
    # 2. 销毁自定义链
    # ----------------------------------------------------------

    # DNS 重定向链（nat）
    iptables -t nat -F "$MB_DNS_CHAIN" 2>/dev/null
    iptables -t nat -X "$MB_DNS_CHAIN" 2>/dev/null

    # 局域网代理链（mangle）
    iptables -t mangle -F "$MB_PROXY_CHAIN" 2>/dev/null
    iptables -t mangle -X "$MB_PROXY_CHAIN" 2>/dev/null

    # 局域网代理链（nat/REDIRECT 回退）
    iptables -t nat -F "$MB_PROXY_CHAIN" 2>/dev/null
    iptables -t nat -X "$MB_PROXY_CHAIN" 2>/dev/null

    # 路由器自身代理链（mangle）
    iptables -t nat -F "$MB_ONESELF_CHAIN" 2>/dev/null
    iptables -t nat -X "$MB_ONESELF_CHAIN" 2>/dev/null

    # ----------------------------------------------------------
    # 3. 清理策略路由
    # ----------------------------------------------------------

    while ip rule del fwmark "$MB_FWMARK" table "$MB_ROUTE_TABLE" 2>/dev/null; do
        :
    done

    ip route flush table "$MB_ROUTE_TABLE" 2>/dev/null

    # ----------------------------------------------------------
    # 4. 销毁 IPSET 白名单，MAC 黑名单, MAC 白名单, IPSET 黑名单
    # ----------------------------------------------------------

    ipset destroy "$MB_IPSET_NAME" 2>/dev/null
    ipset destroy "$MB_IPSET_CUSTOM_NAME" 2>/dev/null
    ipset destroy "$MB_IPSET_SSID_NAME" 2>/dev/null
    ipset destroy "$MB_IPSET_BLACKLIST_NAME" 2>/dev/null
    ipset destroy "$MB_IPSET_GFW_NAME" 2>/dev/null
    ipset destroy "$MB_MAC_BLACKLIST_NAME" 2>/dev/null
    ipset destroy "$MB_MAC_WHITELIST_NAME" 2>/dev/null
    ipset destroy "$MB_IPSET_NAME_V6" 2>/dev/null
    ipset destroy "$MB_IPSET_CUSTOM_NAME_V6" 2>/dev/null
    ipset destroy "$MB_IPSET_BLACKLIST_NAME_V6" 2>/dev/null

    # ----------------------------------------------------------
    # 5. 清理 IPv6
    # ----------------------------------------------------------

    clear_iptables_ipv6
}

# ==========================================
# 清理 IPv6 防火墙规则及策略路由
# ==========================================
clear_iptables_ipv6()
{
    [ "$MB_ENABLE_IPV6" != "1" ] && return 0

    print_line "clear IPv6 iptables and routing rules"

    # ----------------------------------------------------------
    # 1. 删除主链中的跳转规则（Jump）
    #    防止自定义链仍被引用，导致无法删除。
    # ----------------------------------------------------------

    # DNS 重定向入口（nat）
    while ip6tables -t nat -D PREROUTING -i br0 -p udp --dport 53 -j "$MB_DNS_CHAIN_V6" 2>/dev/null; do :; done
    while ip6tables -t nat -D PREROUTING -i br0 -p tcp --dport 53 -j "$MB_DNS_CHAIN_V6" 2>/dev/null; do :; done

    # 局域网代理入口（mangle）
    while ip6tables -t mangle -D PREROUTING -i br0 -p tcp --dport 53 -j RETURN 2>/dev/null; do :; done
    while ip6tables -t mangle -D PREROUTING -i br0 -p udp --dport 53 -j RETURN 2>/dev/null; do :; done
    while ip6tables -t mangle -D PREROUTING -i br0 -j "$MB_PROXY_CHAIN_V6" 2>/dev/null; do :; done

    # 路由器自身代理入口（OUTPUT）
    while ip6tables -t nat -D OUTPUT -p tcp -j "$MB_ONESELF_CHAIN_V6" 2>/dev/null; do :; done
    #while ip6tables -t nat -D OUTPUT -p udp -j "$MB_ONESELF_CHAIN_V6" 2>/dev/null; do :; done

    # ----------------------------------------------------------
    # 2. 销毁自定义链
    # ----------------------------------------------------------

    # DNS 重定向链（nat）
    ip6tables -t nat -F "$MB_DNS_CHAIN_V6" 2>/dev/null
    ip6tables -t nat -X "$MB_DNS_CHAIN_V6" 2>/dev/null

    # 局域网代理链（mangle）
    ip6tables -t mangle -F "$MB_PROXY_CHAIN_V6" 2>/dev/null
    ip6tables -t mangle -X "$MB_PROXY_CHAIN_V6" 2>/dev/null

    # 路由器自身代理链（mangle）
    ip6tables -t nat -F "$MB_ONESELF_CHAIN_V6" 2>/dev/null
    ip6tables -t nat -X "$MB_ONESELF_CHAIN_V6" 2>/dev/null

    # ----------------------------------------------------------
    # 3. 清理 IPv6 策略路由
    # ----------------------------------------------------------

    while ip -6 rule del fwmark "$MB_FWMARK" table "$MB_ROUTE_TABLE" 2>/dev/null; do
        :
    done

    ip -6 route flush table "$MB_ROUTE_TABLE" 2>/dev/null

    # ----------------------------------------------------------
    # 4. 销毁 IPv6 IPSET 白名单, IPV6 IPSET 黑名单
    # ----------------------------------------------------------

    ipset destroy "$MB_IPSET_NAME_V6" 2>/dev/null
    ipset destroy "$MB_IPSET_CUSTOM_NAME_V6" 2>/dev/null
    ipset destroy "$MB_IPSET_BLACKLIST_NAME_V6" 2>/dev/null
    ipset destroy "$MB_IPSET_GFW_NAME_V6" 2>/dev/null
    ipset destroy "$MB_IPSET_SSID_NAME_V6" 2>/dev/null

}

#=========================================
# 路由器本机流量透明代理（IPv4 TCP REDIRECT）
#=========================================
setup_oneself_redirect()
{
    print_line "setting up router oneself tcp redirect proxy"

    local runtime_mode="rule"
    if [ -f "${MB_RUNTIME_MODE_FILE}" ]; then
      runtime_mode="$(sed -n '1p' "${MB_RUNTIME_MODE_FILE}" 2>/dev/null)"
    fi
    case "$runtime_mode" in
      rule|gfw|global|direct) ;;
      *) runtime_mode="rule" ;;
    esac

    # ----------------------------------------------------------
    # 1. 本机流量白名单放行
    # ----------------------------------------------------------

    # 放行本地回环地址
    iptables -t nat -A "$MB_ONESELF_CHAIN" -d 127.0.0.0/8 -j RETURN

    # 放行 sing-box 自身流量，防止代理循环
    iptables -t nat -A "$MB_ONESELF_CHAIN" -m mark --mark "$MB_SINGBOX_OUT_MARK" -j RETURN

    # 放行局域网地址
    iptables -t nat -A "$MB_ONESELF_CHAIN" -d 192.168.0.0/16 -j RETURN
    iptables -t nat -A "$MB_ONESELF_CHAIN" -d 172.16.0.0/12 -j RETURN
    iptables -t nat -A "$MB_ONESELF_CHAIN" -d 10.0.0.0/8 -j RETURN

    if [ "$runtime_mode" = "direct" ]; then
        iptables -t nat -A "$MB_ONESELF_CHAIN" -j RETURN
        print_normal "🔍 总体运行模式为全局直连，不接管路由器本机代理流量。"
        setup_oneself_redirect_ipv6
        return 0
    fi

    if [ "$runtime_mode" = "gfw" ]; then
      # 路由器自身启用透明代理时，GFW/自定义黑名单进入代理，
      # 中国地址/显式白名单与其余流量保持直连。
      iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME" dst -j RETURN
      iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp -m set --match-set "$MB_IPSET_GFW_NAME" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT"
      iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT"
      iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp -m set --match-set "$MB_IPSET_NAME" dst -j RETURN
      iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp --dport 53 -j RETURN
      iptables -t nat -A "$MB_ONESELF_CHAIN" -j RETURN
      print_normal "🔍 路由器本机总体模式为 GFW 黑名单，其余流量直连。"
      while iptables -t nat -D OUTPUT -p tcp -j "$MB_ONESELF_CHAIN" 2>/dev/null; do :; done
      iptables -t nat -A OUTPUT -p tcp -j "$MB_ONESELF_CHAIN"
      setup_oneself_redirect_ipv6
      return 0
    fi

    if [ "$runtime_mode" = "rule" ]; then
      # 自定义域名直连集合已在前面 RETURN；普通黑名单 IP 强制走代理
      iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME" dst -j RETURN
      iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT"

      # 放行大陆 IP 直连流量
      iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp -m set --match-set "$MB_IPSET_NAME" dst -j RETURN
    else
      print_normal "🔍 路由器本机总体模式为全局代理，跳过大陆 IP 直连例外。"
    fi

    # 放行本机 DNS 查询
    iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp --dport 53 -j RETURN

    # ----------------------------------------------------------
    # 2. 剩余 TCP 流量 REDIRECT 到 sing-box
    # ----------------------------------------------------------
    iptables -t nat -A "$MB_ONESELF_CHAIN" -p tcp -j REDIRECT --to-ports "$MB_REDIRECT_PORT"

    # ----------------------------------------------------------
    # 3. OUTPUT 主链挂载
    # ----------------------------------------------------------
    while iptables -t nat -D OUTPUT -p tcp -j "$MB_ONESELF_CHAIN" 2>/dev/null; do :; done

    iptables -t nat -A OUTPUT -p tcp -j "$MB_ONESELF_CHAIN"

    # 初始化 IPv6
    setup_oneself_redirect_ipv6
}

#=========================================
# 路由器本机流量透明代理（IPv6 TCP REDIRECT）
#=========================================
setup_oneself_redirect_ipv6()
{
    [ "$MB_ENABLE_IPV6" != "1" ] && return 0

    print_line "setting up router oneself tcp redirect proxy v6"

    local runtime_mode="rule"
    if [ -f "${MB_RUNTIME_MODE_FILE}" ]; then
      runtime_mode="$(sed -n '1p' "${MB_RUNTIME_MODE_FILE}" 2>/dev/null)"
    fi
    case "$runtime_mode" in
      rule|gfw|global|direct) ;;
      *) runtime_mode="rule" ;;
    esac

    # ----------------------------------------------------------
    # 1. IPv6 本机流量白名单放行
    # ----------------------------------------------------------

    # 放行 IPv6 回环地址
    ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -d ::1/128 -j RETURN

    # 放行 sing-box 自身流量，防止代理循环
    ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -m mark --mark "$MB_SINGBOX_OUT_MARK" -j RETURN

    # 放行链路本地地址
    ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -d fe80::/10 -j RETURN

    # 放行 IPv6 私有地址
    ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -d fc00::/7 -j RETURN

    if [ "$runtime_mode" = "direct" ]; then
        ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -j RETURN
        print_normal "🔍 总体运行模式为全局直连，不接管路由器本机 IPv6 代理流量。"
        return 0
    fi

    if [ "$runtime_mode" = "gfw" ]; then
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME_V6" dst -j RETURN
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_GFW_NAME_V6" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT_V6"
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME_V6" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT_V6"
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_NAME_V6" dst -j RETURN
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp --dport 53 -j RETURN
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -j RETURN
      print_normal "🔍 路由器本机 IPv6 总体模式为 GFW 黑名单，其余流量直连。"
      while ip6tables -t nat -D OUTPUT -p tcp -j "$MB_ONESELF_CHAIN_V6" 2>/dev/null; do :; done
      ip6tables -t nat -A OUTPUT -p tcp -j "$MB_ONESELF_CHAIN_V6"
      return 0
    fi

    if [ "$runtime_mode" = "rule" ]; then
      # 自定义域名直连集合已在前面 RETURN；普通黑名单 IPv6 IP 强制走代理
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_CUSTOM_NAME_V6" dst -j RETURN
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_BLACKLIST_NAME_V6" dst -j REDIRECT --to-ports "$MB_REDIRECT_PORT_V6"

      # 放行大陆 IPv6 IP 直连流量
      ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp -m set --match-set "$MB_IPSET_NAME_V6" dst -j RETURN
    else
      print_normal "🔍 路由器本机 IPv6 总体模式为全局代理，跳过大陆 IP 直连例外。"
    fi

    # 放行本机 DNS 查询
    ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp --dport 53 -j RETURN

    # ----------------------------------------------------------
    # 2. 剩余 TCP 流量 REDIRECT 到 sing-box
    # ----------------------------------------------------------
    ip6tables -t nat -A "$MB_ONESELF_CHAIN_V6" -p tcp -j REDIRECT --to-ports "$MB_REDIRECT_PORT_V6"

    # ----------------------------------------------------------
    # 3. OUTPUT 主链挂载
    # ----------------------------------------------------------
    while ip6tables -t nat -D OUTPUT -p tcp -j "$MB_ONESELF_CHAIN_V6" 2>/dev/null; do :; done

    ip6tables -t nat -A OUTPUT -p tcp -j "$MB_ONESELF_CHAIN_V6"
}

# =========================================
# 检测是否在路由器中运行
# 如果在路由器中运行，返回 0；否则返回 1
# =========================================
is_running_on_router() {
    if type nvram >/dev/null 2>&1; then
        return 0  # 是路由器环境
    else
        return 1  # 不是路由器环境
    fi
}
