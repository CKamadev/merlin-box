#!/bin/sh

# merlin-box MTK offline installer for ASUSWRT/KoolCenter Software Center.

MODULE="merlinbox"
VERSION="1.1.16"
DEST="/jffs/merlin-box"
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname "$0")" 2>/dev/null && pwd)
PRESERVED_DB="/tmp/merlinbox-db.$$"
PRESERVED_RES="/tmp/merlinbox-res.$$"
AUTOSTART=0
[ -f "$SCRIPT_DIR/start-on-install" ] && AUTOSTART=1

# The software center runs install.sh through start-stop-daemon, whose PATH is
# not consistent across Merlin/MTK firmware builds.  Resolve dbus once and use
# the absolute path when possible; otherwise the software center cannot see
# the version written by this installer and falls back to 0.1.
DBUS_BIN=""
if command -v dbus >/dev/null 2>&1; then
    DBUS_BIN="$(command -v dbus)"
else
    for candidate in /usr/sbin/dbus /usr/bin/dbus /sbin/dbus /bin/dbus /koolshare/bin/dbus; do
        if [ -x "$candidate" ]; then
            DBUS_BIN="$candidate"
            break
        fi
    done
fi

cleanup_preserved_state() {
    rm -f "$PRESERVED_DB" 2>/dev/null || true
    rm -rf "$PRESERVED_RES" 2>/dev/null || true
}

trap cleanup_preserved_state 0 1 2 15

if [ -f "/koolshare/scripts/base.sh" ]; then
    . "/koolshare/scripts/base.sh"
fi

log_msg() {
    if command -v echo_date >/dev/null 2>&1; then
        echo_date "$*"
    else
        echo "[merlinbox] $*"
    fi
}

fail_install() {
    log_msg "安装失败：$*"
    exit 1
}

emit_tail_log() {
    local label="$1"
    local path="$2"
    [ -f "$path" ] || return 0
    log_msg "${label}（最近 160 行）："
    tail -n 160 "$path" 2>/dev/null | while IFS= read -r line; do
        log_msg "${label}: ${line}"
    done
}

model="$(nvram get odmpid 2>/dev/null)"
[ -n "$model" ] || model="$(nvram get productid 2>/dev/null)"
arch="$(uname -m 2>/dev/null)"

case "$arch" in
    aarch64|arm64) ;;
    *) fail_install "仅支持 64 位 ARM/MTK 固件，当前架构为 ${arch:-unknown}" ;;
esac

case "$model" in
    TX-AX6000|TX_AX6000|TUF-AX6000|TUF_AX6000|TUF-AX4200Q|RT-AX57_Go|GS7|ZenWiFi_BT8P|GS7_Air|GS-BE7200X)
        ;;
    *)
        fail_install "当前机型未列入 MTK 兼容清单：${model:-unknown}"
        ;;
esac

[ -d "/jffs" ] || fail_install "未找到 JFFS 分区"
test_file="/jffs/.merlinbox-write-test.$$"
touch "$test_file" 2>/dev/null || fail_install "/jffs 不可写"
rm -f "$test_file"

# 替换文件前只停止 merlin-box 自己的实例；安装完成后保持停止，避免安装过程
# 在未检查过的配置上自动改写 DNS/防火墙。用户可在页面或 SSH 中手动启动。
if [ -f "/tmp/merlin-box.pid" ] || [ -f "/tmp/merlin-box-singbox.pid" ] || [ -f "/tmp/merlin-box-smartdns.pid" ] || [ -f "/tmp/merlin-box-webui.pid" ]; then
    if [ -x "$DEST/merlin-box.sh" ]; then
        log_msg "检测到正在运行的 merlin-box，安装前先停止它。"
        /bin/ash "$DEST/merlin-box.sh" stop >/tmp/merlinbox-install.log 2>&1 || true
        /bin/ash "$DEST/merlin-box.sh" stop_server >>/tmp/merlinbox-install.log 2>&1 || true
    fi
fi

mkdir -p "$DEST" || fail_install "无法创建 $DEST"

# 升级时保留现有数据库、节点、订阅和用户规则。离线包内的 db/res 仅用于
# 首次安装默认值；直接递归覆盖会导致升级后登录账号和分流名单丢失。
if [ -f "$DEST/db/db.json" ]; then
    cp -f "$DEST/db/db.json" "$PRESERVED_DB" || fail_install "无法备份现有数据库"
fi
if [ -d "$DEST/res" ]; then
    cp -Rf "$DEST/res" "$PRESERVED_RES" || fail_install "无法备份现有规则"
fi

items="bin conf db res scripts sh wwwroot merlin-box.sh start_merlin_box.sh LICENSE README.md README.zh-CN.md"
for item in $items; do
    [ -e "$SCRIPT_DIR/$item" ] || continue
    cp -Rf "$SCRIPT_DIR/$item" "$DEST/" || fail_install "复制 $item 失败"
done

if [ -f "$PRESERVED_DB" ]; then
    mkdir -p "$DEST/db" || fail_install "无法恢复数据库目录"
    cp -f "$PRESERVED_DB" "$DEST/db/db.json" || fail_install "无法恢复现有数据库"
fi
if [ -d "$PRESERVED_RES" ]; then
    mkdir -p "$DEST/res" || fail_install "无法恢复规则目录"
    cp -Rf "$PRESERVED_RES/." "$DEST/res/" || fail_install "无法恢复现有规则"
fi

# SS-ID 的国内规则是随包转换并校验的内置快照，升级时用新包中的版本更新；
# 用户自定义规则仍保存在其他独立文件中，不受影响。
for bundled_rule in ssid-cn-domain.srs ssid-cn-ip4.txt; do
    if [ -f "$SCRIPT_DIR/res/$bundled_rule" ]; then
        cp -f "$SCRIPT_DIR/res/$bundled_rule" "$DEST/res/$bundled_rule" ||
            fail_install "更新 SS-ID 规则 $bundled_rule 失败"
    fi
done

# 1.1.5 端口迁移：保留用户节点/路由规则的同时，把旧版本生成的
# sing-box 入站和 SmartDNS 本机 SOCKS 上游切换到新端口。节点自身的
# server_port 不在 listen_port 字段中，不会被误改。
if [ -f "$DEST/conf/config.json" ]; then
    sed -i \
        -e 's/"listen_port"[[:space:]]*:[[:space:]]*65001/"listen_port": 65101/g' \
        -e 's/"listen_port"[[:space:]]*:[[:space:]]*65002/"listen_port": 65102/g' \
        -e 's/"listen_port"[[:space:]]*:[[:space:]]*65003/"listen_port": 65103/g' \
        "$DEST/conf/config.json" || fail_install "迁移 sing-box 监听端口失败"
fi
if [ -f "$DEST/conf/smartdns.conf" ]; then
    sed -i 's|127\.0\.0\.1:65001|127.0.0.1:65101|g' "$DEST/conf/smartdns.conf" ||
        fail_install "迁移 SmartDNS SOCKS 端口失败"
fi

# 升级时保留用户规则的同时补齐新版本新增的内置资源。尤其是 GFW
# 黑名单文件，旧安装通常没有它；缺少该文件时 SmartDNS 无法加载 GFW 集合。
for builtin_rule in gfw-site.txt; do
    if [ ! -f "$DEST/res/$builtin_rule" ] && [ -f "$SCRIPT_DIR/res/$builtin_rule" ]; then
        cp -f "$SCRIPT_DIR/res/$builtin_rule" "$DEST/res/$builtin_rule" ||
            fail_install "复制内置规则 $builtin_rule 失败"
    fi
done

mkdir -p "$DEST/logs"
if [ ! -f "$DEST/conf/config.json" ] && [ -f "$DEST/conf/config.json.example" ]; then
    cp -f "$DEST/conf/config.json.example" "$DEST/conf/config.json" || fail_install "创建初始配置失败"
fi

chmod 755 "$DEST/merlin-box.sh" "$DEST/start_merlin_box.sh" 2>/dev/null || true
chmod 755 "$DEST/bin/"* "$DEST/scripts/"*.sh "$DEST/sh/"*.sh 2>/dev/null || true
chmod 755 "$DEST/scripts/dnsmasq.postconf" 2>/dev/null || true
chmod 600 "$DEST/conf/config.json" 2>/dev/null || true

# 安装 WAN 事件钩子，让 enabled 状态下的服务在路由器重拨/重启后自动
# 恢复；没有 enabled 标记时钩子只记录并退出，不会改变用户的手动停用。
if [ -x "$DEST/merlin-box.sh" ]; then
    /bin/ash "$DEST/merlin-box.sh" install >/tmp/merlinbox-boot-install.log 2>&1 ||
        log_msg "WAN 启动钩子安装失败，可稍后手动执行：${DEST}/merlin-box.sh install"
fi

if [ -d "/koolshare/webs" ] && [ -f "$SCRIPT_DIR/webs/Module_merlinbox.asp" ]; then
    cp -f "$SCRIPT_DIR/webs/Module_merlinbox.asp" "/koolshare/webs/Module_merlinbox.asp" || fail_install "安装软件中心页面失败"
fi

if [ -n "$DBUS_BIN" ]; then
    # Keep both the module-local version and the software-center metadata in
    # sync, following the convention used by fancyss and other KoolCenter
    # plugins.  The latter is the value shown on the installed-card UI.
    "$DBUS_BIN" set "${MODULE}_version=${VERSION}"
    "$DBUS_BIN" set "softcenter_module_${MODULE}_name=merlinbox"
    "$DBUS_BIN" set "softcenter_module_${MODULE}_title=merlin-box MTK"
    "$DBUS_BIN" set "softcenter_module_${MODULE}_description=sing-box + SmartDNS for MTK Merlin routers"
    "$DBUS_BIN" set "softcenter_module_${MODULE}_version=${VERSION}"
    "$DBUS_BIN" set "softcenter_module_${MODULE}_install=1"
else
    log_msg "未找到 dbus 命令，软件中心可能把版本显示为默认值 0.1。"
fi

# Software Center serves installed icons from /res/icon-<module>.png, which
# maps to /koolshare/res on the router.  The package copy under /jffs alone is
# not visible to that UI, so install the generated icon explicitly.
if [ -f "$SCRIPT_DIR/res/icon-merlinbox.png" ] && [ -d "/koolshare/res" ]; then
    cp -f "$SCRIPT_DIR/res/icon-merlinbox.png" "/koolshare/res/icon-merlinbox.png" ||
        fail_install "安装软件中心图标失败"
fi

if [ "$AUTOSTART" = "1" ]; then
    log_msg "检测到自动启动标记，启动 merlin-box 服务。"
    "$DEST/merlin-box.sh" start >/tmp/merlinbox-start.log 2>&1
    start_status="$?"
    emit_tail_log "merlin-box 启动日志" /tmp/merlinbox-start.log
    [ "$start_status" -eq 0 ] ||
        fail_install "merlin-box 启动失败，详情见 /tmp/merlinbox-start.log"
    # WEBUI 仅用于首次配置；核心服务成功后即视为安装成功。
    "$DEST/merlin-box.sh" server >/tmp/merlinbox-server.log 2>&1
    server_status="$?"
    emit_tail_log "WebUI 启动日志" /tmp/merlinbox-server.log
    [ "$server_status" -eq 0 ] ||
        log_msg "WEBUI 启动失败，可稍后手动执行：${DEST}/merlin-box.sh server"
fi

log_msg "merlin-box ${VERSION} 已安装到 ${DEST}（${model}/${arch}）。"
if [ "$AUTOSTART" = "1" ]; then
    log_msg "服务已按部署请求启动；如需手动重启：${DEST}/merlin-box.sh restart"
else
    log_msg "安装过程不会自动启动服务；确认配置后执行：${DEST}/merlin-box.sh start"
fi
exit 0
