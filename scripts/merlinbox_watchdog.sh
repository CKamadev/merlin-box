#!/bin/sh

# merlin-box watchdog for ASUSWRT-Merlin/MTK.
#
# The watchdog is deliberately stateful: it only repairs a service after
# merlin-box.sh start has written watchdog.enabled=enabled.  merlin-box.sh
# stop writes disabled, so a user who intentionally turns the proxy off is
# not immediately overridden by this background process.

ROOT_DIR=$(CDPATH= cd -- "$(dirname "$0")/.." 2>/dev/null && pwd)
LOG_HELPER="${ROOT_DIR}/sh/log.sh"
if [ -r "$LOG_HELPER" ]; then
    . "$LOG_HELPER"
fi
if ! type mb_rotate_log_file >/dev/null 2>&1; then
    # Keep compatibility with an older installation directory during an
    # upgrade. The helper is included in every new package, so this is only a
    # safe no-op fallback while files are being replaced.
    mb_rotate_log_file() { return 0; }
fi
if ! type mb_trim_log_file >/dev/null 2>&1; then
    mb_trim_log_file() { return 0; }
fi
STATE_DIR="${MB_DNSMASQ_STATE_DIR:-/jffs/merlin-box-state}"
ENABLED_FILE="${MB_WATCHDOG_ENABLED_FILE:-${STATE_DIR}/watchdog.enabled}"
WATCHDOG_PID_FILE="${MB_WATCHDOG_PID_FILE:-/tmp/merlin-box-watchdog.pid}"
WATCHDOG_LOG_FILE="${MB_WATCHDOG_LOG_FILE:-/tmp/merlin-box-watchdog.log}"
WATCHDOG_STATE_FILE="${MB_WATCHDOG_STATE_FILE:-/tmp/merlin-box-watchdog-recovery.state}"
START_OPTIONS_FILE="${MB_START_OPTIONS_FILE:-${STATE_DIR}/start-options}"
SERVICE_PID_FILE="/tmp/merlin-box.pid"
SINGBOX_PID_FILE="/tmp/merlin-box-singbox.pid"
SMARTDNS_PID_FILE="/tmp/merlin-box-smartdns.pid"
WEBUI_PID_FILE="${MB_WEBUI_PID_FILE:-/tmp/merlin-box-webui.pid}"
SOCKS_PORT=65101
TPROXY_PORT=65102
REDIRECT_PORT=65103
SOCKS_PORT_V6=65111
TPROXY_PORT_V6=65112
REDIRECT_PORT_V6=65113
WEBUI_PORT=17808
CHECK_INTERVAL="${MB_WATCHDOG_INTERVAL:-30}"
WATCHDOG_MAX_RESTARTS="${MB_WATCHDOG_MAX_RESTARTS:-3}"
WATCHDOG_RESTART_WINDOW="${MB_WATCHDOG_RESTART_WINDOW:-3600}"
WATCHDOG_INITIAL_BACKOFF="${MB_WATCHDOG_INITIAL_BACKOFF:-60}"
WATCHDOG_MAX_BACKOFF="${MB_WATCHDOG_MAX_BACKOFF:-300}"
WATCHDOG_STABLE_SECONDS="${MB_WATCHDOG_STABLE_SECONDS:-3600}"
WATCHDOG_NOTICE_INTERVAL="${MB_WATCHDOG_NOTICE_INTERVAL:-300}"
WATCHDOG_LOG_MAX_BYTES="${MB_WATCHDOG_LOG_MAX_BYTES:-65536}"
WATCHDOG_OPERATION_LOG_MAX_BYTES="${MB_WATCHDOG_OPERATION_LOG_MAX_BYTES:-131072}"
# 低频内存采样直接复用 watchdog 进程，避免再常驻一个采样器进程。
# 默认每 5 分钟记录一次，日志限制在 128 KiB 内，适合 /tmp tmpfs。
MEMORY_SAMPLE_INTERVAL="${MB_MEMORY_SAMPLE_INTERVAL:-300}"
MEMORY_LOG_FILE="${MB_MEMORY_LOG_FILE:-/tmp/merlin-box-memory.log}"
MEMORY_LOG_MAX_BYTES="${MB_MEMORY_LOG_MAX_BYTES:-131072}"
MEMORY_WARN_AVAILABLE_KB="${MB_MEMORY_WARN_AVAILABLE_KB:-65536}"
MEMORY_CRITICAL_AVAILABLE_KB="${MB_MEMORY_CRITICAL_AVAILABLE_KB:-32768}"
SINGBOX_LOG_FILE="${MB_SINGBOX_LOG_FILE:-${ROOT_DIR}/logs/sing-box.log}"
SINGBOX_CONFIG_LOG_FILE="${MB_SINGBOX_CONFIG_LOG_FILE:-${ROOT_DIR}/logs/singbox-bin.log}"
SINGBOX_LOG_MAX_BYTES="${MB_SINGBOX_LOG_MAX_BYTES:-65536}"
PROC_ROOT="${MB_PROC_ROOT:-/proc}"
MEMORY_LAST_SAMPLE=0

positive_or_default() {
    local value="$1" fallback="$2"
    case "$value" in
        ''|*[!0-9]*) printf '%s\n' "$fallback" ;;
        *)
            if [ "$value" -gt 0 ] 2>/dev/null; then
                printf '%s\n' "$value"
            else
                printf '%s\n' "$fallback"
            fi
            ;;
    esac
}

CHECK_INTERVAL="$(positive_or_default "$CHECK_INTERVAL" 30)"
WATCHDOG_MAX_RESTARTS="$(positive_or_default "$WATCHDOG_MAX_RESTARTS" 3)"
WATCHDOG_RESTART_WINDOW="$(positive_or_default "$WATCHDOG_RESTART_WINDOW" 3600)"
WATCHDOG_INITIAL_BACKOFF="$(positive_or_default "$WATCHDOG_INITIAL_BACKOFF" 60)"
WATCHDOG_MAX_BACKOFF="$(positive_or_default "$WATCHDOG_MAX_BACKOFF" 300)"
WATCHDOG_STABLE_SECONDS="$(positive_or_default "$WATCHDOG_STABLE_SECONDS" 3600)"
WATCHDOG_NOTICE_INTERVAL="$(positive_or_default "$WATCHDOG_NOTICE_INTERVAL" 300)"
WATCHDOG_LOG_MAX_BYTES="$(positive_or_default "$WATCHDOG_LOG_MAX_BYTES" 65536)"
WATCHDOG_OPERATION_LOG_MAX_BYTES="$(positive_or_default "$WATCHDOG_OPERATION_LOG_MAX_BYTES" 131072)"
MEMORY_SAMPLE_INTERVAL="$(positive_or_default "$MEMORY_SAMPLE_INTERVAL" 300)"
MEMORY_LOG_MAX_BYTES="$(positive_or_default "$MEMORY_LOG_MAX_BYTES" 131072)"
MEMORY_WARN_AVAILABLE_KB="$(positive_or_default "$MEMORY_WARN_AVAILABLE_KB" 65536)"
MEMORY_CRITICAL_AVAILABLE_KB="$(positive_or_default "$MEMORY_CRITICAL_AVAILABLE_KB" 32768)"
SINGBOX_LOG_MAX_BYTES="$(positive_or_default "$SINGBOX_LOG_MAX_BYTES" 65536)"
# 采样过于频繁会增加 awk/date 唤醒次数，也会让日志失去低频诊断意义。
if [ "$MEMORY_SAMPLE_INTERVAL" -lt 60 ] 2>/dev/null; then
    MEMORY_SAMPLE_INTERVAL=60
fi
if [ "$WATCHDOG_MAX_BACKOFF" -lt "$WATCHDOG_INITIAL_BACKOFF" ] 2>/dev/null; then
    WATCHDOG_MAX_BACKOFF="$WATCHDOG_INITIAL_BACKOFF"
fi
if [ "$MEMORY_CRITICAL_AVAILABLE_KB" -ge "$MEMORY_WARN_AVAILABLE_KB" ] 2>/dev/null; then
    MEMORY_CRITICAL_AVAILABLE_KB=32768
    MEMORY_WARN_AVAILABLE_KB=65536
fi

log_msg() {
    mkdir -p "$(dirname "$WATCHDOG_LOG_FILE")" 2>/dev/null
    mb_rotate_log_file "$WATCHDOG_LOG_FILE" "$WATCHDOG_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    printf '[%s] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" >> "$WATCHDOG_LOG_FILE"
    if type logger >/dev/null 2>&1; then
        logger -t merlin-box-watchdog "$*"
    fi

    # Keep the diagnostic log bounded on routers with a small JFFS/tmpfs.
    mb_rotate_log_file "$WATCHDOG_LOG_FILE" "$WATCHDOG_LOG_MAX_BYTES" >/dev/null 2>&1 || true
}

# Recovery state is data, never shell code. Only the explicitly supported keys
# are read, and updates are written to a temporary file before an atomic move.
RECOVERY_ATTEMPTS=0
RECOVERY_WINDOW_START=0
RECOVERY_NEXT_RETRY=0
RECOVERY_CIRCUIT_OPEN=0
RECOVERY_HEALTHY_SINCE=0
RECOVERY_LAST_NOTICE=0

recovery_read_value() {
    local key="$1"
    case "$key" in
        attempts|window_start|next_retry|circuit_open|healthy_since|last_notice) ;;
        *) return 1 ;;
    esac
    [ -f "$WATCHDOG_STATE_FILE" ] || return 1
    sed -n "s/^${key}=//p" "$WATCHDOG_STATE_FILE" 2>/dev/null | sed -n '1p'
}

recovery_uint_or_zero() {
    case "${1:-}" in
        ''|*[!0-9]*) printf '0\n' ;;
        *) printf '%s\n' "$1" ;;
    esac
}

recovery_now() {
    local now
    now="$(date +%s 2>/dev/null)"
    case "$now" in
        ''|*[!0-9]*) return 1 ;;
        *) printf '%s\n' "$now" ;;
    esac
}

recovery_load() {
    RECOVERY_ATTEMPTS="$(recovery_uint_or_zero "$(recovery_read_value attempts)")"
    RECOVERY_WINDOW_START="$(recovery_uint_or_zero "$(recovery_read_value window_start)")"
    RECOVERY_NEXT_RETRY="$(recovery_uint_or_zero "$(recovery_read_value next_retry)")"
    RECOVERY_HEALTHY_SINCE="$(recovery_uint_or_zero "$(recovery_read_value healthy_since)")"
    RECOVERY_LAST_NOTICE="$(recovery_uint_or_zero "$(recovery_read_value last_notice)")"
    case "$(recovery_read_value circuit_open)" in
        1) RECOVERY_CIRCUIT_OPEN=1 ;;
        *) RECOVERY_CIRCUIT_OPEN=0 ;;
    esac
}

recovery_save() {
    local temp
    mkdir -p "$(dirname "$WATCHDOG_STATE_FILE")" 2>/dev/null || return 1
    temp="${WATCHDOG_STATE_FILE}.tmp.$$"
    if ! (
        umask 077
        printf 'attempts=%s\n' "$RECOVERY_ATTEMPTS"
        printf 'window_start=%s\n' "$RECOVERY_WINDOW_START"
        printf 'next_retry=%s\n' "$RECOVERY_NEXT_RETRY"
        printf 'circuit_open=%s\n' "$RECOVERY_CIRCUIT_OPEN"
        printf 'healthy_since=%s\n' "$RECOVERY_HEALTHY_SINCE"
        printf 'last_notice=%s\n' "$RECOVERY_LAST_NOTICE"
    ) > "$temp" 2>/dev/null; then
        rm -f "$temp"
        return 1
    fi
    if mv -f "$temp" "$WATCHDOG_STATE_FILE" 2>/dev/null; then
        return 0
    fi
    rm -f "$temp"
    return 1
}

reset_recovery_state() {
    rm -f "$WATCHDOG_STATE_FILE" "${WATCHDOG_STATE_FILE}.tmp.$$"
    RECOVERY_ATTEMPTS=0
    RECOVERY_WINDOW_START=0
    RECOVERY_NEXT_RETRY=0
    RECOVERY_CIRCUIT_OPEN=0
    RECOVERY_HEALTHY_SINCE=0
    RECOVERY_LAST_NOTICE=0
}

recovery_notice() {
    local message="$*" now last elapsed
    now="$(recovery_now 2>/dev/null)" || {
        log_msg "$message"
        return 0
    }
    last="$(recovery_uint_or_zero "$RECOVERY_LAST_NOTICE")"
    if [ "$last" -eq 0 ] 2>/dev/null ||
        [ "$now" -lt "$last" ] 2>/dev/null; then
        elapsed="$WATCHDOG_NOTICE_INTERVAL"
    else
        elapsed=$((now - last))
    fi
    if [ "$last" -eq 0 ] 2>/dev/null || [ "$elapsed" -ge "$WATCHDOG_NOTICE_INTERVAL" ] 2>/dev/null; then
        log_msg "$message"
        RECOVERY_LAST_NOTICE="$now"
        recovery_save >/dev/null 2>&1 || true
    fi
}

recovery_mark_healthy() {
    local now elapsed
    recovery_load
    # 熔断是明确的人工介入信号；即使其它组件随后把服务带回，也不在
    # 未确认原因前自动清除熔断，避免下一次故障再次进入重启循环。
    if [ "$RECOVERY_CIRCUIT_OPEN" -eq 1 ] 2>/dev/null; then
        return 0
    fi
    if [ "$RECOVERY_ATTEMPTS" -eq 0 ] 2>/dev/null; then
        return 0
    fi
    now="$(recovery_now 2>/dev/null)" || return 0
    if [ "$RECOVERY_HEALTHY_SINCE" -eq 0 ] 2>/dev/null ||
        [ "$now" -lt "$RECOVERY_HEALTHY_SINCE" ] 2>/dev/null; then
        RECOVERY_HEALTHY_SINCE="$now"
        recovery_save >/dev/null 2>&1 || true
        return 0
    fi
    elapsed=$((now - RECOVERY_HEALTHY_SINCE))
    if [ "$elapsed" -ge "$WATCHDOG_STABLE_SECONDS" ] 2>/dev/null; then
        log_msg "代理核心已稳定 ${WATCHDOG_STABLE_SECONDS}s，清除自动恢复计数"
        reset_recovery_state
    fi
}

recovery_can_attempt() {
    local now elapsed backoff step
    recovery_load
    now="$(recovery_now 2>/dev/null)" || {
        recovery_notice "无法读取当前时间，暂不执行自动恢复"
        return 1
    }

    if [ "$RECOVERY_CIRCUIT_OPEN" -eq 1 ] 2>/dev/null; then
        recovery_notice "自动恢复熔断已打开，等待手动 watchdog reset 或 merlin-box start"
        return 1
    fi

    if [ "$RECOVERY_WINDOW_START" -eq 0 ] 2>/dev/null ||
        [ "$now" -lt "$RECOVERY_WINDOW_START" ] 2>/dev/null; then
        RECOVERY_ATTEMPTS=0
        RECOVERY_WINDOW_START="$now"
        RECOVERY_NEXT_RETRY=0
        RECOVERY_HEALTHY_SINCE=0
        RECOVERY_LAST_NOTICE=0
    else
        elapsed=$((now - RECOVERY_WINDOW_START))
        if [ "$elapsed" -ge "$WATCHDOG_RESTART_WINDOW" ] 2>/dev/null; then
            RECOVERY_ATTEMPTS=0
            RECOVERY_WINDOW_START="$now"
            RECOVERY_NEXT_RETRY=0
            RECOVERY_HEALTHY_SINCE=0
            RECOVERY_LAST_NOTICE=0
        fi
    fi

    if [ "$RECOVERY_NEXT_RETRY" -gt "$now" ] 2>/dev/null; then
        recovery_notice "自动恢复退避中，还需 $((RECOVERY_NEXT_RETRY - now))s"
        return 1
    fi

    if [ "$RECOVERY_ATTEMPTS" -ge "$WATCHDOG_MAX_RESTARTS" ] 2>/dev/null; then
        RECOVERY_CIRCUIT_OPEN=1
        recovery_save >/dev/null 2>&1 || true
        log_msg "自动恢复已达 ${WATCHDOG_MAX_RESTARTS} 次/${WATCHDOG_RESTART_WINDOW}s，打开熔断；请执行 watchdog reset 或 merlin-box start"
        return 1
    fi

    RECOVERY_ATTEMPTS=$((RECOVERY_ATTEMPTS + 1))
    backoff="$WATCHDOG_INITIAL_BACKOFF"
    step=1
    while [ "$step" -lt "$RECOVERY_ATTEMPTS" ] 2>/dev/null; do
        if [ "$backoff" -ge "$WATCHDOG_MAX_BACKOFF" ] 2>/dev/null; then
            backoff="$WATCHDOG_MAX_BACKOFF"
            break
        fi
        backoff=$((backoff * 2))
        if [ "$backoff" -gt "$WATCHDOG_MAX_BACKOFF" ] 2>/dev/null; then
            backoff="$WATCHDOG_MAX_BACKOFF"
        fi
        step=$((step + 1))
    done
    RECOVERY_NEXT_RETRY=$((now + backoff))
    RECOVERY_HEALTHY_SINCE=0
    if ! recovery_save; then
        log_msg "无法保存自动恢复状态，跳过本次恢复以避免重启循环"
        return 1
    fi
    log_msg "执行第 ${RECOVERY_ATTEMPTS} 次自动恢复；若再次失败将退避 ${backoff}s"
    return 0
}

recovery_status() {
    recovery_load
    if [ "$RECOVERY_CIRCUIT_OPEN" -eq 1 ] 2>/dev/null; then
        printf 'recovery=circuit-open\n'
    elif [ "$RECOVERY_ATTEMPTS" -gt 0 ] 2>/dev/null; then
        printf 'recovery=attempts-%s next-retry=%s\n' "$RECOVERY_ATTEMPTS" "$RECOVERY_NEXT_RETRY"
    else
        printf 'recovery=ready\n'
    fi
}

enabled() {
    [ -f "$ENABLED_FILE" ] && [ "$(sed -n '1p' "$ENABLED_FILE" 2>/dev/null)" = "enabled" ]
}

read_pid() {
    local pid_file="$1"
    [ -s "$pid_file" ] || return 1
    sed -n '1p' "$pid_file" 2>/dev/null
}

proc_value() {
    local file="$1" key="$2" value
    [ -r "$file" ] || {
        printf 'na'
        return 0
    }
    # meminfo 使用 `Key: value`，vmstat 使用 `key value`；两种格式都支持。
    value="$(awk -v key="$key" '$1 == key ":" {print $2; exit} $1 == key {print $2; exit}' "$file" 2>/dev/null)"
    case "$value" in
        ''|*[!0-9]*) printf 'na' ;;
        *) printf '%s' "$value" ;;
    esac
}

process_status_value() {
    local pid_file="$1" key="$2" pid
    pid="$(read_pid "$pid_file")"
    case "$pid" in
        ''|*[!0-9]*) printf 'na'; return 0 ;;
    esac
    proc_value "${PROC_ROOT}/${pid}/status" "$key"
}

memory_sample_now() {
    local now
    now="$(date +%s 2>/dev/null)"
    case "$now" in
        ''|*[!0-9]*) return 1 ;;
        *) printf '%s' "$now" ;;
    esac
}

sample_memory() {
    local force="${1:-0}" now sample_time elapsed
    local mem_total mem_free mem_available buffers cached shmem slab sreclaimable sunreclaim swap_total swap_free oom_kill pressure
    local singbox_rss singbox_vm singbox_threads smartdns_rss smartdns_vm smartdns_threads
    local webui_rss webui_vm webui_threads

    now="$(memory_sample_now 2>/dev/null)" || return 1
    if [ "$force" != "1" ] && [ "$MEMORY_LAST_SAMPLE" -gt 0 ] 2>/dev/null; then
        if [ "$now" -ge "$MEMORY_LAST_SAMPLE" ] 2>/dev/null; then
            elapsed=$((now - MEMORY_LAST_SAMPLE))
            [ "$elapsed" -lt "$MEMORY_SAMPLE_INTERVAL" ] 2>/dev/null && return 0
        fi
    fi
    MEMORY_LAST_SAMPLE="$now"
    sample_time="$(date '+%Y-%m-%dT%H:%M:%S%z' 2>/dev/null)"
    [ -n "$sample_time" ] || sample_time="$now"

    mem_total="$(proc_value "${PROC_ROOT}/meminfo" MemTotal)"
    mem_free="$(proc_value "${PROC_ROOT}/meminfo" MemFree)"
    mem_available="$(proc_value "${PROC_ROOT}/meminfo" MemAvailable)"
    [ "$mem_available" = "na" ] && mem_available="$mem_free"
    buffers="$(proc_value "${PROC_ROOT}/meminfo" Buffers)"
    cached="$(proc_value "${PROC_ROOT}/meminfo" Cached)"
    shmem="$(proc_value "${PROC_ROOT}/meminfo" Shmem)"
    slab="$(proc_value "${PROC_ROOT}/meminfo" Slab)"
    sreclaimable="$(proc_value "${PROC_ROOT}/meminfo" SReclaimable)"
    sunreclaim="$(proc_value "${PROC_ROOT}/meminfo" SUnreclaim)"
    swap_total="$(proc_value "${PROC_ROOT}/meminfo" SwapTotal)"
    swap_free="$(proc_value "${PROC_ROOT}/meminfo" SwapFree)"
    oom_kill="$(proc_value "${PROC_ROOT}/vmstat" oom_kill)"
    pressure="na"
    case "$mem_available" in
        ''|na) ;;
        *)
            if [ "$mem_available" -lt "$MEMORY_CRITICAL_AVAILABLE_KB" ] 2>/dev/null; then
                pressure="critical"
            elif [ "$mem_available" -lt "$MEMORY_WARN_AVAILABLE_KB" ] 2>/dev/null; then
                pressure="warn"
            else
                pressure="normal"
            fi
            ;;
    esac
    singbox_rss="$(process_status_value "$SINGBOX_PID_FILE" VmRSS)"
    singbox_vm="$(process_status_value "$SINGBOX_PID_FILE" VmSize)"
    singbox_threads="$(process_status_value "$SINGBOX_PID_FILE" Threads)"
    smartdns_rss="$(process_status_value "$SMARTDNS_PID_FILE" VmRSS)"
    smartdns_vm="$(process_status_value "$SMARTDNS_PID_FILE" VmSize)"
    smartdns_threads="$(process_status_value "$SMARTDNS_PID_FILE" Threads)"
    webui_rss="$(process_status_value "$WEBUI_PID_FILE" VmRSS)"
    webui_vm="$(process_status_value "$WEBUI_PID_FILE" VmSize)"
    webui_threads="$(process_status_value "$WEBUI_PID_FILE" Threads)"

    mkdir -p "$(dirname "$MEMORY_LOG_FILE")" 2>/dev/null || return 1
    mb_rotate_log_file "$MEMORY_LOG_FILE" "$MEMORY_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    printf 'ts=%s epoch=%s mem_total_kb=%s mem_free_kb=%s mem_available_kb=%s buffers_kb=%s cached_kb=%s shmem_kb=%s slab_kb=%s sreclaimable_kb=%s sunreclaim_kb=%s swap_total_kb=%s swap_free_kb=%s oom_kill=%s mem_pressure=%s rss_singbox_kb=%s vmsize_singbox_kb=%s threads_singbox=%s rss_smartdns_kb=%s vmsize_smartdns_kb=%s threads_smartdns=%s rss_webui_kb=%s vmsize_webui_kb=%s threads_webui=%s\n' \
        "$sample_time" "$now" "$mem_total" "$mem_free" "$mem_available" "$buffers" "$cached" "$shmem" "$slab" "$sreclaimable" "$sunreclaim" "$swap_total" "$swap_free" "$oom_kill" "$pressure" \
        "$singbox_rss" "$singbox_vm" "$singbox_threads" "$smartdns_rss" "$smartdns_vm" "$smartdns_threads" "$webui_rss" "$webui_vm" "$webui_threads" \
        >> "$MEMORY_LOG_FILE" 2>/dev/null || return 1
    mb_rotate_log_file "$MEMORY_LOG_FILE" "$MEMORY_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    # sing-box keeps both stderr and configured error output open while it is
    # running.  Trim in place so the daemon does not continue writing to an
    # unlinked inode after a rename-based rotation.
    mb_trim_log_file "$SINGBOX_LOG_FILE" "$SINGBOX_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    mb_trim_log_file "$SINGBOX_CONFIG_LOG_FILE" "$SINGBOX_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    if [ "$pressure" = "critical" ]; then
        log_msg "内存压力达到 critical：MemAvailable=${mem_available}KiB（阈值 ${MEMORY_CRITICAL_AVAILABLE_KB}KiB），不会自动重启 sing-box；请检查 /tmp/merlin-box-memory.log 与系统 OOM 日志。"
    elif [ "$pressure" = "warn" ]; then
        log_msg "内存压力达到 warn：MemAvailable=${mem_available}KiB（阈值 ${MEMORY_WARN_AVAILABLE_KB}KiB）。"
    fi
    return 0
}

process_cmdline() {
    local pid="$1"
    [ -r "/proc/${pid}/cmdline" ] || return 1
    tr '\000' ' ' < "/proc/${pid}/cmdline" 2>/dev/null
}

process_matches() {
    local pid="$1"
    local binary="$2"
    local cmdline
    case "$pid" in
        ''|*[!0-9]*) return 1 ;;
    esac
    kill -0 "$pid" 2>/dev/null || return 1
    cmdline="$(process_cmdline "$pid")"
    case "$cmdline" in
        *"$binary"*) return 0 ;;
    esac
    return 1
}

singbox_alive() {
    local pid
    pid="$(read_pid "$SINGBOX_PID_FILE")" || return 1
    process_matches "$pid" "$ROOT_DIR/bin/sing-box"
}

smartdns_alive() {
    local pid
    pid="$(read_pid "$SMARTDNS_PID_FILE")" || return 1
    process_matches "$pid" "$ROOT_DIR/bin/smartdns"
}

webui_alive() {
    local pid cmdline
    pid="$(read_pid "$WEBUI_PID_FILE")"
    if [ -n "$pid" ]; then
        cmdline="$(process_cmdline "$pid")"
        case "$cmdline" in
            *"$ROOT_DIR/bin/merlin-box"*" server"*)
                kill -0 "$pid" 2>/dev/null && return 0
                ;;
        esac
    fi

    # Compatibility fallback for a WebUI started by a pre-watchdog build.
    ps 2>/dev/null | grep -v grep | grep -q "merlin-box.* server"
}

service_alive() {
    # Checking both owned components catches a dead SmartDNS process even when
    # sing-box itself is still alive and the main PID file has not gone stale.
    singbox_alive && smartdns_alive
}

start_with_saved_options() {
    local options status start_log_file
    options="$(sed -n '1p' "$START_OPTIONS_FILE" 2>/dev/null)"
    case "$options" in
        ''|*[!0-1\ ]*) options="1 1 0 0" ;;
    esac

    log_msg "检测到代理核心不完整，开始自恢复（IPv4 端口 socks=${SOCKS_PORT}, tproxy=${TPROXY_PORT}, redirect=${REDIRECT_PORT}；IPv6 端口 socks=${SOCKS_PORT_V6}, tproxy=${TPROXY_PORT_V6}, redirect=${REDIRECT_PORT_V6}）"
    # 只允许四个由 merlin-box.sh 自己写入的 0/1 参数，避免状态文件被
    # 意外改写后变成任意命令参数。
    start_log_file="/tmp/merlinbox-start.log"
    mb_rotate_log_file "$start_log_file" "$WATCHDOG_OPERATION_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    MB_WATCHDOG_SELF_HEAL=1 "$ROOT_DIR/merlin-box.sh" start $options >> "$start_log_file" 2>&1
    status="$?"
    mb_rotate_log_file "$start_log_file" "$WATCHDOG_OPERATION_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    if [ "$status" -eq 0 ]; then
        log_msg "代理核心自恢复完成"
    else
        log_msg "代理核心自恢复失败，退出码=${status}；下个周期继续检查"
    fi
    return "$status"
}

ensure_webui() {
    local server_log_file
    if webui_alive; then
        return 0
    fi
    log_msg "检测到 WebUI 未运行，重新启动管理页面（端口 ${WEBUI_PORT}）"
    server_log_file="/tmp/merlinbox-server.log"
    mb_rotate_log_file "$server_log_file" "$WATCHDOG_OPERATION_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    "$ROOT_DIR/merlin-box.sh" server >> "$server_log_file" 2>&1
    local server_status="$?"
    mb_rotate_log_file "$server_log_file" "$WATCHDOG_OPERATION_LOG_MAX_BYTES" >/dev/null 2>&1 || true
    if webui_alive; then
        log_msg "WebUI 已恢复"
        return 0
    fi
    log_msg "WebUI 恢复失败（退出码=${server_status}）；请检查 /tmp/merlinbox-server.log"
    return 1
}

watchdog_running() {
    local pid
    pid="$(read_pid "$WATCHDOG_PID_FILE")" || return 1
    kill -0 "$pid" 2>/dev/null
}

run_loop() {
    log_msg "watchdog 已启动，检查间隔 ${CHECK_INTERVAL}s"
    while enabled; do
        # 首次进入循环立即采样，后续由低频间隔控制；采样失败不影响代理自恢复。
        sample_memory 0 >/dev/null 2>&1 || true
        if service_alive; then
            recovery_mark_healthy
        else
            # 删除失效的聚合 PID，让 start 走完整的启动路径；sing-box 和
            # SmartDNS 各自的 PID 文件仍由它们自己的启动函数安全处理。
            rm -f "$SERVICE_PID_FILE"
            if recovery_can_attempt; then
                start_with_saved_options
            fi
        fi

        # 代理启用时同时保证页面可达，便于核心异常时用户仍能进入页面停用。
        if enabled; then
            ensure_webui
        fi
        sleep "$CHECK_INTERVAL"
    done
    log_msg "watchdog 检测到 disabled 标记，退出"
}

start_from_boot() {
    if ! enabled; then
        return 0
    fi
    if watchdog_running; then
        return 0
    fi
    rm -f "$WATCHDOG_PID_FILE"
    nohup "$0" loop >> "$WATCHDOG_LOG_FILE" 2>&1 &
    printf '%s\n' "$!" > "$WATCHDOG_PID_FILE"
}

stop_from_command() {
    printf '%s\n' disabled > "$ENABLED_FILE"
    local pid
    pid="$(read_pid "$WATCHDOG_PID_FILE")"
    case "$pid" in
        ''|*[!0-9]*) ;;
        *) kill -15 "$pid" 2>/dev/null; sleep 1; kill -9 "$pid" 2>/dev/null ;;
    esac
    rm -f "$WATCHDOG_PID_FILE"
}

case "${1:-loop}" in
    loop) run_loop ;;
    boot) start_from_boot ;;
    status)
        if enabled; then printf 'enabled\n'; else printf 'disabled\n'; fi
        if watchdog_running; then printf 'running\n'; else printf 'stopped\n'; fi
        if service_alive; then printf 'proxy=healthy\n'; else printf 'proxy=down\n'; fi
        if webui_alive; then printf 'webui=healthy\n'; else printf 'webui=down\n'; fi
        printf 'memory_log=%s interval=%ss\n' "$MEMORY_LOG_FILE" "$MEMORY_SAMPLE_INTERVAL"
        recovery_status
        ;;
    sample)
        if sample_memory 1; then
            printf 'memory_sample=%s\n' "$MEMORY_LOG_FILE"
        else
            printf 'memory_sample=failed\n' >&2
            exit 1
        fi
        ;;
    stop) stop_from_command ;;
    reset)
        reset_recovery_state
        printf 'recovery=reset\n'
        ;;
    *)
        printf 'usage: %s {loop|boot|status|sample|stop|reset}\n' "$0" >&2
        exit 2
        ;;
esac
