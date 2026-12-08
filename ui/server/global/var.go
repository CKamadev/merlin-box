/*
 * # merlin-box - A sing-box + smartdns routing and proxy script solution for ASUSWRT-Merlin routers.
 * # Copyright (C) 2026 LandDuck <https://github.com/LandDuck/>
 * #
 * # This program is free software: you can redistribute it and/or modify
 * # it under the terms of the GNU General Public License as published by
 * # the Free Software Foundation, either version 3 of the License, or
 * # (at your option) any later version.
 * #
 * # This program is distributed in the hope that it will be useful,
 * # but WITHOUT ANY WARRANTY; without even the implied warranty of
 * # MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * # GNU General Public License for more details.
 * #
 * # You should have received a copy of the GNU General Public License
 * # along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package global

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

var serviceLogMu sync.RWMutex

// maxServiceLogBytes 限制内存中保留的最近一次操作输出，避免多次
// watchdog/启动操作或异常长输出让 WebUI 进程持续增长。运行日志文件仍
// 由 monitor handler 按尾部读取，不依赖这里保存完整历史。
const maxServiceLogBytes = 96 * 1024

// ServiceLog 保存最近一次 merlin-box 脚本执行输出
var ServiceLog string

// ServiceRunning 标记当前是否有脚本在执行
var ServiceRunning bool

// SetServiceLog 设置最新脚本输出日志
func SetServiceLog(log string) {
	serviceLogMu.Lock()
	defer serviceLogMu.Unlock()
	ServiceLog = trimServiceLog(log)
}

// AppendServiceLog 追加脚本输出日志
func AppendServiceLog(log string) {
	serviceLogMu.Lock()
	ServiceLog = trimServiceLog(ServiceLog + log)
	serviceLogMu.Unlock()

	// 仅广播本次增量；历史快照由 service_log API 提供，避免每行重复发送
	// 整段日志给 WebSocket 客户端。
	LogHub.Broadcast(log)
}

// GetServiceLog 获取最新脚本输出日志
func GetServiceLog() string {
	serviceLogMu.RLock()
	defer serviceLogMu.RUnlock()
	return ServiceLog
}

// trimServiceLog 从日志尾部保留至多 maxServiceLogBytes，并尽量从完整行
// 开始，避免前端看到半行 UTF-8/ANSI 输出。
func trimServiceLog(log string) string {
	if len(log) <= maxServiceLogBytes {
		return log
	}
	trimmed := log[len(log)-maxServiceLogBytes:]
	if index := strings.IndexByte(trimmed, '\n'); index >= 0 && index+1 < len(trimmed) {
		trimmed = trimmed[index+1:]
	}
	return trimmed
}

// SetServiceRunning 设置脚本运行状态
func SetServiceRunning(running bool) {
	serviceLogMu.Lock()
	defer serviceLogMu.Unlock()
	ServiceRunning = running
}

// IsServiceRunning 当前是否有脚本在执行
func IsServiceRunning() bool {
	serviceLogMu.RLock()
	defer serviceLogMu.RUnlock()
	return ServiceRunning
}

// LogHub 管理所有 WebSocket 日志订阅者。
// 每个订阅者使用有限缓冲，慢客户端会丢弃过期增量，不会反向阻塞
// 服务操作或无限制地占用路由器内存。
type logHub struct {
	mu          sync.RWMutex
	subscribers map[chan string]struct{}
}

var LogHub = &logHub{
	subscribers: make(map[chan string]struct{}),
}

// Subscribe 注册一个日志订阅者，返回接收日志的只读 channel。
func (h *logHub) Subscribe() <-chan string {
	ch := make(chan string, 256)
	h.mu.Lock()
	h.subscribers[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

// Unsubscribe 取消订阅并关闭 channel。
func (h *logHub) Unsubscribe(ch <-chan string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for subscriber := range h.subscribers {
		if subscriber == ch {
			delete(h.subscribers, subscriber)
			close(subscriber)
			return
		}
	}
}

// Broadcast 向所有订阅者广播一条日志。满载的订阅者直接丢弃本条，
// 保证日志展示不会拖慢核心服务。
func (h *logHub) Broadcast(line string) {
	if line == "" {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for subscriber := range h.subscribers {
		select {
		case subscriber <- line:
		default:
		}
	}
}

// EnvDev 开发环境
// EnvProd 生产环境
const (
	EnvDev       string = "development"
	EnvProd      string = "production"
	DefaultPort  int    = 17808
	SocksPort    int    = 65101
	TProxyPort   int    = 65102
	RedirectPort int    = 65103
	// IPv6 transparent-proxy listeners use separate ports.  Keeping address
	// families separate avoids relying on Linux's bindv6only setting.
	SocksPortV6    int = 65111
	TProxyPortV6   int = 65112
	RedirectPortV6 int = 65113
)

// CurrentEnv 当前环境变量，默认为开发环境
var CurrentEnv = EnvDev

// WorkingDir 当前工作目录
var WorkingDir string

// Version 程序版本号，可在构建时通过 -ldflags 覆盖
var Version = "1.1.14"

// AuthTokenExpireMinutes token 过期时间（分钟）
var authToken string
var authUsername string

// authExpireAt token 过期时间
var authExpireAt time.Time

// authMu 用于保护 authToken 和 authExpireAt 的读写锁
var authMu sync.RWMutex

// AuthTokenExpireMinutes token 过期时间（分钟）
func IssueAuthToken(username string) (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}

	token := hex.EncodeToString(buffer)
	authMu.Lock()
	authToken = token
	authUsername = username
	authExpireAt = time.Now().Add(time.Duration(AuthTokenExpireMinutes) * time.Minute)
	authMu.Unlock()
	return token, nil
}

// ValidateAndRefreshAuthToken 验证 token 是否有效，并刷新过期时间
func ValidateAndRefreshAuthToken(token string) bool {
	now := time.Now()

	authMu.Lock()
	defer authMu.Unlock()
	if token == "" || token != authToken || now.After(authExpireAt) {
		return false
	}

	authExpireAt = now.Add(time.Duration(AuthTokenExpireMinutes) * time.Minute)
	return true
}

// RevokeAuthToken 撤销 token
func RevokeAuthToken(token string) {
	authMu.Lock()
	defer authMu.Unlock()
	if token == authToken {
		authToken = ""
		authUsername = ""
		authExpireAt = time.Time{}
	}
}

// GetAuthUsername 获取当前 token 对应的用户名
func GetAuthUsername(token string) string {
	authMu.RLock()
	defer authMu.RUnlock()
	if token == "" || token != authToken || time.Now().After(authExpireAt) {
		return ""
	}
	return authUsername
}
