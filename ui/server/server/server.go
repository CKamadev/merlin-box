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

package server

import (
	"flag"
	"fmt"
	"io"
	"merlin-box-ui/global"
	"merlin-box-ui/handlers"
	logger "merlin-box-ui/helper/log"
	"merlin-box-ui/middleware"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// startHTTPServer 启动 HTTP 服务器
func startHTTPServer(port int) {
	logger.Debug("Starting HTTP server on port ", port)

	router := chi.NewRouter()

	router.Use(middleware.Auth)

	staticDir := "./wwwroot"
	if os.Getenv("APP_ENV") == global.EnvDev {
		staticDir = "./../front"
	} else {
		global.CurrentEnv = global.EnvProd
	}
	logger.Debug("Using static directory: ", staticDir)

	router.Get("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("embedded") == "1" {
			http.SetCookie(w, &http.Cookie{
				Name:     "merlinbox_embedded",
				Value:    "1",
				Path:     "/",
				MaxAge:   86400 * 30,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(staticDir, "index.html"))
	})
	router.Handle("/*", http.FileServer(http.Dir(staticDir)))

	router.Post("/api/login", handlers.Login)
	router.Post("/api/init", handlers.Init)
	router.Post("/api/status", handlers.Status)
	router.Post("/api/logout", handlers.Logout)
	router.Post("/api/change_password", handlers.ChangePassword)
	router.Post("/api/get_device_control_config", handlers.GetDeviceControlConfig)
	router.Post("/api/save_device_control_config", handlers.SaveDeviceControlConfig)
	router.Post("/api/get_ip4_control_config", handlers.GetIP4ControlConfig)
	router.Post("/api/save_ip4_control_config", handlers.SaveIP4ControlConfig)
	router.Post("/api/get_ip6_control_config", handlers.GetIP6ControlConfig)
	router.Post("/api/save_ip6_control_config", handlers.SaveIP6ControlConfig)
	router.Post("/api/get_domain_control_config", handlers.GetDomainControlConfig)
	router.Post("/api/save_domain_control_config", handlers.SaveDomainControlConfig)
	router.Post("/api/get_base_config", handlers.GetBaseConfig)
	router.Post("/api/save_base_config", handlers.SaveBaseConfig)
	router.Post("/api/start", handlers.Start)
	router.Post("/api/stop", handlers.Stop)
	router.Post("/api/restart", handlers.Restart)
	// 保留旧版轮询接口，兼容未更新的前端；新版主页优先使用 WebSocket。
	router.Post("/api/service_log", handlers.GetServiceLog)
	router.Get("/api/ws/log", handlers.LogWS)
	router.Post("/api/runtime_log", handlers.GetRuntimeLog)
	router.Post("/api/traffic_stats", handlers.GetTrafficStats)
	router.Post("/api/traffic_stats_reset", handlers.ResetTrafficStats)
	router.Post("/api/proxy_check", handlers.ProxyCheck)
	router.Post("/api/show_dhcp_client_list", handlers.ShowDhcpClientList)
	router.Post("/api/add_node", handlers.AddNode)
	router.Post("/api/load_node_list", handlers.GetNodeList)
	router.Post("/api/delete_node", handlers.DeleteNode)
	router.Post("/api/set_default_node", handlers.SetDefaultNode)
	router.Post("/api/set_runtime_mode", handlers.SetRuntimeMode)
	router.Post("/api/set_node_enabled", handlers.SetNodeEnabled)
	router.Post("/api/ping_node", handlers.PingNode)
	router.Post("/api/ping_nodes", handlers.PingNodes)
	router.Post("/api/web_latency", handlers.WebLatency)
	router.Post("/api/update_node", handlers.UpdateNode)
	router.Post("/api/rebuild_config", handlers.RebuildConfig)
	router.Post("/api/get_subscriptions", handlers.GetSubscriptions)
	router.Post("/api/subscription_capabilities", handlers.GetSubscriptionCapabilities)
	router.Post("/api/save_subscription", handlers.SaveSubscription)
	router.Post("/api/delete_subscription", handlers.DeleteSubscription)
	router.Post("/api/refresh_subscription", handlers.RefreshSubscription)
	router.Post("/api/get_access_control", handlers.GetAccessControl)
	router.Post("/api/save_access_control", handlers.SaveAccessControl)
	router.Post("/api/check_rule_sources", handlers.CheckRuleSources)
	router.Post("/api/update_rules", handlers.UpdateRules)
	router.Post("/api/update_rule_lists", handlers.UpdateRuleLists)

	//router.Post("/api/save_path", handlers.SavePath)
	//router.Post("/api/test", handlers.Test)

	logger.Success("HTTP server is running on port ", port)

	address := ":" + strconv.Itoa(port)
	server := &http.Server{
		Addr:              address,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	if err := server.ListenAndServe(); err != nil {
		logger.Error("HTTP server failed: ", err)
		os.Exit(1)
	}
}

// RunServer 运行 HTTP 服务器
func RunServer(args []string) error {
	logger.Debug("Initializing server command with args: ", args)
	// Mark production before the scheduler can refresh a subscription.  This
	// makes rebuildRuntimeConfig fail closed if the packaged sing-box binary is
	// missing, even during the short HTTP listener startup window.
	global.CurrentEnv = global.EnvProd
	flagSet := flag.NewFlagSet("server", flag.ContinueOnError)
	flagSet.SetOutput(io.Discard)

	port := flagSet.Int("port", global.DefaultPort, "HTTP server port")
	if err := flagSet.Parse(args); err != nil {
		logger.Warn("usage: ", filepath.Base(os.Args[0]), " server --port <port>")
		logger.Error("invalid server arguments: ", err)
		return fmt.Errorf("usage: %s server --port <port>", filepath.Base(os.Args[0]))
	}
	if flagSet.NArg() > 0 {
		logger.Warn("server command does not accept positional arguments: ", flagSet.Args())
		return fmt.Errorf("server command does not accept positional arguments: %v", flagSet.Args())
	}
	handlers.StartSubscriptionScheduler()
	if *port < 1 || *port > 65535 {
		logger.Warn("invalid port: ", *port)
		return fmt.Errorf("invalid port: %d", *port)
	}

	startHTTPServer(*port)
	return nil
}
