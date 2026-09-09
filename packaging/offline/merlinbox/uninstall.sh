#!/bin/sh

DEST="/jffs/merlin-box"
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

if [ -x "$DEST/merlin-box.sh" ]; then
    /bin/ash "$DEST/merlin-box.sh" stop >/tmp/merlinbox-uninstall.log 2>&1 || true
    /bin/ash "$DEST/merlin-box.sh" stop_server >>/tmp/merlinbox-uninstall.log 2>&1 || true
    /bin/ash "$DEST/merlin-box.sh" uninstall >>/tmp/merlinbox-uninstall.log 2>&1 || true
fi

rm -f "/koolshare/webs/Module_merlinbox.asp" "/koolshare/scripts/merlinbox_control.sh" "/koolshare/res/icon-merlinbox.png"
rm -rf "$DEST" "/jffs/merlin-box-state"

if command -v dbus >/dev/null 2>&1; then
    dbus remove softcenter_module_merlinbox_name 2>/dev/null || true
    dbus remove softcenter_module_merlinbox_title 2>/dev/null || true
    dbus remove softcenter_module_merlinbox_description 2>/dev/null || true
    dbus remove softcenter_module_merlinbox_version 2>/dev/null || true
    dbus remove softcenter_module_merlinbox_install 2>/dev/null || true
fi

log_msg "merlin-box 已卸载。"
exit 0
