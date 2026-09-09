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

package handlers

import (
	"merlin-box-ui/global"
	httpHelper "merlin-box-ui/helper/http"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	wsWriteWait  = 10 * time.Second
	wsPongWait   = 90 * time.Second
	wsPingPeriod = 30 * time.Second
)

var wsUpgrader = websocket.Upgrader{
	// 仅允许同一 host 的浏览器页面建立连接。空 Origin 兼容 curl/非浏览器
	// 客户端，但不放宽带有其它站点 Origin 的跨站 WebSocket 请求。
	CheckOrigin: func(r *http.Request) bool {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			return true
		}
		parsed, err := url.Parse(origin)
		return err == nil && strings.EqualFold(parsed.Host, r.Host)
	},
}

// isEmbeddedWebSocketRequest 与 middleware.Auth 的嵌入页判断保持一致。
// 软件中心 iframe 没有 merlin-box 登录 token 时，仍可通过同源嵌入会话
// 查看自己的操作日志；普通访问必须提供有效 token。
func isEmbeddedWebSocketRequest(r *http.Request) bool {
	if r.URL.Query().Get("embedded") == "1" {
		return true
	}
	cookie, err := r.Cookie("merlinbox_embedded")
	if err == nil && cookie.Value == "1" {
		return true
	}
	referer, err := url.Parse(r.Referer())
	return err == nil && strings.EqualFold(referer.Host, r.Host) && referer.Query().Get("embedded") == "1"
}

// LogWS 处理 WebSocket 连接，向客户端实时推送服务操作日志。
// 认证方式：优先读 Authorization 请求头，其次读 URL query 参数 token。
func LogWS(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(token, "Bearer ") {
		token = strings.TrimSpace(strings.TrimPrefix(token, "Bearer "))
	}
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if !isEmbeddedWebSocketRequest(r) && !global.ValidateAndRefreshAuthToken(token) {
		httpHelper.ResponseRequireLogin(w)
		return
	}

	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wsPongWait))
	})

	ch := global.LogHub.Subscribe()
	defer global.LogHub.Unsubscribe(ch)

	// gorilla/websocket 要求同一连接最多一个并发读者和一个并发写者。
	// 读协程只负责感知浏览器关闭，写循环负责日志和心跳。
	closeCh := make(chan struct{})
	var closeOnce sync.Once
	signalClose := func() { closeOnce.Do(func() { close(closeCh) }) }
	go func() {
		defer signalClose()
		for {
			if _, _, readErr := conn.ReadMessage(); readErr != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(wsPingPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-closeCh:
			return
		case line, ok := <-ch:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := conn.WriteMessage(websocket.TextMessage, []byte(line)); err != nil {
				return
			}
		case <-ticker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(wsWriteWait)); err != nil {
				return
			}
		}
	}
}
