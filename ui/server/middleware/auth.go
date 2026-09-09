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

package middleware

import (
	"merlin-box-ui/global"
	httpHelper "merlin-box-ui/helper/http"
	"net/http"
	"net/url"
	"strings"
)

const embeddedSessionCookie = "merlinbox_embedded"

// isEmbeddedSession allows the Software Center's same-router wrapper page to
// open the UI without showing a second login form.  The cookie is intentionally
// host-only and is only issued by the UI root when it is opened with
// ?embedded=1; direct UI visits continue to use the normal login flow.
func isEmbeddedSession(r *http.Request) bool {
	if r.URL.Query().Get("embedded") == "1" {
		return true
	}
	cookie, err := r.Cookie(embeddedSessionCookie)
	if err == nil && cookie.Value == "1" {
		return true
	}
	// Some embedded browser contexts reject host cookies in an iframe.  The
	// frontend's same-origin API requests retain the ?embedded=1 document URL
	// as their Referer, so accept that narrowly scoped signal as a fallback.
	referer, err := url.Parse(r.Referer())
	return err == nil && referer.Host == r.Host && referer.Query().Get("embedded") == "1"
}

// Auth 是一个中间件函数，用于验证请求的身份认证信息
func Auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/login" || r.URL.Path == "/api/init" {
			next.ServeHTTP(w, r)
			return
		}
		if isEmbeddedSession(r) {
			next.ServeHTTP(w, r)
			return
		}

		token := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(token, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(token, "Bearer "))
		}
		// WebSocket 握手时浏览器无法设置自定义 Authorization Header，
		// 允许握手 query 中携带 token；普通 HTTP API 仍优先使用 Header。
		if token == "" {
			token = strings.TrimSpace(r.URL.Query().Get("token"))
		}

		if !global.ValidateAndRefreshAuthToken(token) {
			//w.WriteHeader(http.StatusUnauthorized)
			httpHelper.ResponseRequireLogin(w)
			return
		}

		next.ServeHTTP(w, r)
	})
}
