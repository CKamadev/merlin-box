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


/**
 * StatusPanel
 */
class Status extends React.Component {

    //定义一个setTimeout的定时器
    #timer = null;

    //新版上游实现的实时日志通道；失败时回退到旧的 service_log 轮询。
    #ws = null;
    #wsReconnectTimer = null;
    #mounted = false;

    //定义一个获取日志的定时器
    #getLogTimer = null;

    //操作完成后自动关闭日志弹窗的定时器
    #logCloseTimer = null;

    //定义一个日志变量
    #log = "";

    //当前操作的完成标记，用于 WebSocket 模式下自动关闭弹窗。
    #completionMarkers = [];

    //定义一个日志计数器
    #logCount = 0;

    /**
     * 构造方法
     * @param props
     */
    constructor(props) {
        super(props);
        this.state = {
            status: 0, //0未运行 1运行中
            runningTime: "",
            workingDir: "",
            domesticDelay: "--",
            internationalDelay: "--"
        };
    }

    /**
     * 第一次挂载后
     */
    componentDidMount() {
        this.#mounted = true;
        this.#refreshStatus();
        this.#connectWS();
    }

    /**
     * 组件卸载
     */
    componentWillUnmount() {
        this.#mounted = false;
        this.#stopTimer();
        this.#stopOperationLogPolling();
        this.#closeWS();
    }

    /**
     * 建立 WebSocket 日志连接。软件中心嵌入页携带 embedded 标记时，
     * 后端会沿用嵌入会话；普通页面则把登录 token 放进握手 query。
     */
    #connectWS() {
        if (!this.#mounted || (this.#ws && this.#ws.readyState <= 1)) return;

        const token = this.$storage.get(this.$storage.keys.token) || '';
        const params = [];
        if (token) params.push(`token=${encodeURIComponent(token)}`);
        try {
            if (new URLSearchParams(location.search).get("embedded") === "1") {
                params.push("embedded=1");
            }
        } catch (e) {
            if (location.search.indexOf("embedded=1") !== -1) params.push("embedded=1");
        }
        const protocol = location.protocol === 'https:' ? 'wss' : 'ws';
        const query = params.length > 0 ? `?${params.join("&")}` : "";
        const ws = new WebSocket(`${protocol}://${location.host}/api/ws/log${query}`);

        ws.onmessage = (event) => {
            const raw = event.data || "";
            const line = String(raw)
                .replace(/\x1b\[[0-9;]*m/g, "")
                .replace(/\r\n|\r|\n/g, "<br/>");
            this.#log += line;
            // 与后端 ServiceLog 的上限保持一致，避免长时间打开主页时
            // 浏览器端也持续保留所有历史输出。
            if (this.#log.length > 96 * 1024) {
                this.#log = this.#log.slice(-96 * 1024);
            }
            if (this.#completionMarkers.some((marker) => String(raw).includes(marker) || this.#log.includes(marker))) {
                this.#scheduleLogClose();
            }
        };

        ws.onerror = () => {
            // 连接失败时不阻塞代理操作；showOperationLog 会启用兼容轮询。
            if (this.#completionMarkers.length > 0) this.#getLog(this.#completionMarkers, false);
        };
        ws.onclose = () => {
            if (this.#ws === ws) this.#ws = null;
            if (this.#mounted && !this.#wsReconnectTimer) {
                this.#wsReconnectTimer = setTimeout(() => {
                    this.#wsReconnectTimer = null;
                    this.#connectWS();
                }, 5000);
            }
        };
        this.#ws = ws;
    }

    /** 关闭 WebSocket 连接及重连定时器。 */
    #closeWS() {
        if (this.#wsReconnectTimer) {
            clearTimeout(this.#wsReconnectTimer);
            this.#wsReconnectTimer = null;
        }
        if (this.#ws) {
            this.#ws.close();
            this.#ws = null;
        }
    }

    #isWebSocketOpen() {
        return this.#ws && this.#ws.readyState === WebSocket.OPEN;
    }

    /**
     * 启动定时器
     */
    #startTimer() {
        this.#timer = setTimeout(() => {
            // 定时器逻辑
            this.#refreshStatus();
        }, 2000);
    }

    /**
     * 刷新状态
     */
    #refreshStatus() {
        this.$http.sendPost({
            url: this.$config.apis.comm_status,
            success: (status) => {
                //console.log("Status:", status);
                this.setState({
                    status: status.status,
                    runningTime: this.$helper.formatDuration(status.duration),
                    workingDir: status.workingDir,
                    domesticDelay: status.domesticDelay,
                    internationalDelay: status.internationalDelay
                });
                // 重新启动定时器
                this.#startTimer();
            }
        });
    }

    /**
     * 停止定时器
     */
    #stopTimer() {
        if (this.#timer) {
            clearTimeout(this.#timer);
            this.#timer = null;
        }
    }

    /**
     * 停止操作日志轮询并取消自动关闭计时。
     */
    #stopOperationLogPolling() {
        if (this.#getLogTimer) {
            clearInterval(this.#getLogTimer);
            this.#getLogTimer = null;
        }
        if (this.#logCloseTimer) {
            clearTimeout(this.#logCloseTimer);
            this.#logCloseTimer = null;
        }
        this.#completionMarkers = [];
    }

    /**
     * 操作日志稳定或出现完成标记后，延迟 3 秒关闭日志弹窗。
     */
    #scheduleLogClose() {
        if (this.#logCloseTimer) return;
        this.#logCloseTimer = setTimeout(() => {
            this.#logCloseTimer = null;
            this.#stopOperationLogPolling();
            this.$helper.closeLayer(null, true);
        }, 3000);
    }

    /**
     * 显示启动/停止/重启日志，并在脚本完成后自动关闭。
     * @param {string} title
     * @param {string[]} completionMarkers
     */
    #showOperationLog(title, completionMarkers) {
        this.#completionMarkers = completionMarkers || [];
        if (!this.#isWebSocketOpen()) {
            this.#getLog(this.#completionMarkers);
        } else if (this.#completionMarkers.some((marker) => this.#log.includes(marker))) {
            this.#scheduleLogClose();
        }
        this.$helper.showLogLayer({
            title,
            okText: "关闭",
            onOk: () => {
                this.#stopOperationLogPolling();
            },
            content: () => {
                return this.#log;
            }
        });
    }

    /**
     * 停止代理
     */
    #stop() {
        this.#stopOperationLogPolling();
        this.$http.sendPost({
            url: this.$config.apis.comm_stop,
            success: () => {
                //this.$helper.success("代理已停止");
                this.#showOperationLog("正在停止代理", ["merlin-box stopped", "[error] 执行 stop 失败"]);
            }
        });
    }

    /**
     * 启动代理
     */
    #start() {
        this.#stopOperationLogPolling();
        this.$http.sendPost({
            url: this.$config.apis.comm_start,
            success: () => {
                //this.$helper.success("代理已启动");
                this.#showOperationLog("正在启动代理", ["merlin-box complete", "[error] 执行 start 失败"]);
            }
        });
    }

    /**
     * 重启代理
     */
    #restart() {
        this.#stopOperationLogPolling();
        this.$http.sendPost({
            url: this.$config.apis.comm_restart,
            success: () => {
                //this.$helper.success("代理已重启");
                this.#showOperationLog("正在重启代理", ["merlin-box complete", "[error] 执行 restart 失败"]);
            }
        });
    }

    /**
     * 获取日志
     */
    #getLog(completionMarkers = [], resetLog = true) {
        this.#logCount = 0;
        if (resetLog) this.#log = "";
        if (this.#getLogTimer) {
            clearInterval(this.#getLogTimer);
            this.#getLogTimer = null;
        }
        this.#getLogTimer = setInterval(() => {
            this.$http.sendPost({
                url: this.$config.apis.comm_service_log,
                success: (log) => {
                    //const serverLog = log.replaceAll("\n", "<br/>");
                    const serverLog = (log || "")
                        .replace(/\x1b\[[0-9;]*m/g, "")
                        .replace(/\r\n|\r|\n/g, "<br/>");
                    if (serverLog !== this.#log) {
                        this.#log = serverLog;
                    } else {
                        this.#logCount++;
                    }
                    if (completionMarkers.some((marker) => serverLog.includes(marker))) {
                        this.#scheduleLogClose();
                    }
                }
            });
            if (this.#logCount > 8) {
                clearInterval(this.#getLogTimer);
                this.#getLogTimer = null;
                // 某些固件脚本输出可能没有标准完成标记；日志连续稳定时
                // 也视为本次操作已结束，仍保留 3 秒阅读时间。
                this.#scheduleLogClose();
            }
        }, 700);
    }

    /**
     * 渲染方法
     * @return
     */
    render() {
        return <div className="system-card mb-item">
            <div className="system-status">
                <div className="system-stat">
                    <div className="stat-label">运行时间</div>
                    {
                        this.state.status === 0 ? <div className="stat-value danger">未运行</div> : <div className="stat-value">{this.state.runningTime}</div>
                    }
                </div>
                <div className="system-stat">
                    <div className="stat-label">核心路径</div>
                    {
                        !this.state.workingDir || this.state.workingDir === "" ? <div className="stat-value status danger">
                            未配置
                        </div> : <div className="stat-value status" title={this.state.workingDir}>
                            {/*<span className="status-dot"/>*/}
                            {this.state.workingDir}
                        </div>
                    }
                </div>
                <div className="system-stat">
                    <div className="stat-label">国内延时</div>
                    <div className="stat-value speed">
                        {this.state.domesticDelay} ms
                    </div>
                </div>
                <div className="system-stat">
                    <div className="stat-label">国际延时</div>
                    <div className="stat-value speed">
                        {this.state.internationalDelay} ms
                    </div>
                </div>
            </div>
            <div className="system-actions">
                {
                    this.state.status === 0 ? <button className="btn-primary" onClick={(e) => {
                        this.#start();
                    }}>
                        <span className="icon-play"/>
                        启动代理
                    </button> : [
                        <button className="btn-secondary" key={"stop"} onClick={(e) => {
                            this.$helper.showAlertLayer({
                                title: "操作提示",
                                content: "确定要停止代理吗？",
                                onCancel: () => {
                                    this.$helper.warning("已取消停止代理");
                                },
                                onOk: () => {
                                    this.#stop();
                                }
                            });
                        }}>
                            <span className="icon-stop"/>
                            停止代理
                        </button>,
                        <button className="btn-secondary" key={"reboot"} onClick={(e) => {
                            this.$helper.showAlertLayer({
                                title: "操作提示",
                                content: "确定要重启代理吗？",
                                onCancel: () => {
                                    this.$helper.warning("已取消重启代理");
                                },
                                onOk: () => {
                                    this.#restart();
                                }
                            });
                        }}>
                            <span className="icon-reboot"/>
                            重启代理
                        </button>
                    ]
                }
            </div>
        </div>
    }
}

export default Status
