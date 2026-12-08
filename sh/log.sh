#!/bin/sh

# Small, BusyBox-compatible log helper shared by the boot and watchdog
# scripts. It trims from the front of an existing file without reading the
# complete file into shell memory.

mb_rotate_log_file() {
    local file max_bytes size temp

    file="${1:-}"
    max_bytes="${2:-131072}"
    [ -n "$file" ] || return 2
    case "$max_bytes" in
        ''|*[!0-9]*) return 2 ;;
    esac
    [ "$max_bytes" -gt 0 ] 2>/dev/null || return 2
    [ -f "$file" ] || return 0

    size="$(wc -c < "$file" 2>/dev/null | tr -d '[:space:]')"
    case "$size" in
        ''|*[!0-9]*) return 1 ;;
    esac
    [ "$size" -gt "$max_bytes" ] 2>/dev/null || return 0

    temp="${file}.tmp.$$"
    if tail -c "$max_bytes" "$file" > "$temp" 2>/dev/null &&
        mv -f "$temp" "$file" 2>/dev/null; then
        return 0
    fi
    rm -f "$temp"
    return 1
}

# Trim a log in place while preserving its inode.  Use this for files whose
# writer keeps an open descriptor (for example sing-box's stderr redirect or
# its own configured output).  Renaming such a file would leave the daemon
# writing to an unlinked inode, making disk usage grow even though the visible
# path appears bounded.
mb_trim_log_file() {
    local file max_bytes size temp

    file="${1:-}"
    max_bytes="${2:-131072}"
    [ -n "$file" ] || return 2
    case "$max_bytes" in
        ''|*[!0-9]*) return 2 ;;
    esac
    [ "$max_bytes" -gt 0 ] 2>/dev/null || return 2
    [ -f "$file" ] || return 0

    size="$(wc -c < "$file" 2>/dev/null | tr -d '[:space:]')"
    case "$size" in
        ''|*[!0-9]*) return 1 ;;
    esac
    [ "$size" -gt "$max_bytes" ] 2>/dev/null || return 0

    temp="${file}.tmp.$$"
    if tail -c "$max_bytes" "$file" > "$temp" 2>/dev/null &&
        cat "$temp" > "$file" 2>/dev/null; then
        rm -f "$temp"
        return 0
    fi
    rm -f "$temp"
    return 1
}
