/**
 * 流量监控、单机代理流量、路由器内存状态与网站出站预判。
 * 接口与连接计数来自路由器 /proc；域名检查来自当前 sing-box 规则。
 */
class TrafficMonitor extends React.Component {
    #timer = null;
    #pending = false;
    #checking = false;
    #pollMs = 3000;
    #maxHistory = 60;

    constructor(props) {
        super(props);
        this.state = {
            traffic: null,
            loading: true,
            error: "",
            domain: "",
            check: null,
            checking: false,
            paused: false,
            resetting: false,
            selectedInterface: "auto",
            showIdleInterfaces: false,
            history: []
        };
    }

    componentDidMount() {
        this.#load();
        this.#startTimer();
        document.addEventListener("visibilitychange", this.#handleVisibilityChange);
    }

    componentWillUnmount() {
        this.#stopTimer();
        document.removeEventListener("visibilitychange", this.#handleVisibilityChange);
    }

    #handleVisibilityChange = () => {
        if (document.hidden) {
            this.#stopTimer();
            return;
        }
        if (!this.state.paused) {
            this.#load();
            this.#startTimer();
        }
    };

    #startTimer() {
        this.#stopTimer();
        if (this.state.paused || document.hidden) return;
        this.#timer = setInterval(() => this.#load(), this.#pollMs);
    }

    #stopTimer() {
        if (this.#timer) {
            clearInterval(this.#timer);
            this.#timer = null;
        }
    }

    #togglePause() {
        const nextPaused = !this.state.paused;
        this.setState({paused: nextPaused}, () => {
            if (nextPaused) {
                this.#stopTimer();
            } else {
                this.#load();
                this.#startTimer();
            }
        });
    }

    #resetTraffic() {
        if (this.state.resetting) return;
        this.setState({resetting: true});
        this.$http.sendPost({
            url: this.$config.apis.comm_traffic_stats_reset,
            success: () => {
                this.setState({history: []});
                this.#helperResetLoad();
                this.$helper.success("已重置流量统计起点");
            },
            fail: (data) => this.$helper.error(data && data.msg ? data.msg : "重置流量统计失败"),
            completed: () => this.setState({resetting: false})
        });
    }

    #helperResetLoad() {
        this.#pending = false;
        this.#load();
    }

    #resolveDisplayMetrics(traffic, selectedInterface) {
        if (!traffic || !traffic.available) {
            return {
                rxRate: 0,
                txRate: 0,
                rxBytes: 0,
                txBytes: 0,
                label: "等待数据"
            };
        }
        const interfaces = Array.isArray(traffic.interfaces) ? traffic.interfaces : [];
        if (selectedInterface && selectedInterface !== "auto") {
            const matched = interfaces.find((item) => item.name === selectedInterface);
            if (matched) {
                return {
                    rxRate: Number(matched.rx_rate) || 0,
                    txRate: Number(matched.tx_rate) || 0,
                    rxBytes: Number(matched.rx_bytes) || 0,
                    txBytes: Number(matched.tx_bytes) || 0,
                    label: `${matched.name}${matched.label ? ` · ${matched.label}` : ""}`
                };
            }
        }
        const primaryName = traffic.primary_interface || "--";
        const primaryLabel = traffic.primary_label ? ` · ${traffic.primary_label}` : "";
        return {
            rxRate: Number(traffic.rx_rate) || 0,
            txRate: Number(traffic.tx_rate) || 0,
            rxBytes: Number(traffic.rx_bytes) || 0,
            txBytes: Number(traffic.tx_bytes) || 0,
            label: `${primaryName}${primaryLabel}`
        };
    }

    #load() {
        if (this.#pending) return;
        this.#pending = true;
        this.$http.sendPost({
            url: this.$config.apis.comm_traffic_stats,
            success: (data) => {
                const traffic = data || null;
                this.setState((prev) => {
                    const interfaces = traffic && Array.isArray(traffic.interfaces) ? traffic.interfaces : [];
                    let selectedInterface = prev.selectedInterface;
                    if (selectedInterface !== "auto" && !interfaces.some((item) => item.name === selectedInterface)) {
                        selectedInterface = "auto";
                    }
                    let history = prev.history;
                    if (traffic && traffic.available) {
                        const metrics = this.#resolveDisplayMetrics(traffic, selectedInterface);
                        history = [...prev.history, {rx: metrics.rxRate, tx: metrics.txRate}].slice(-this.#maxHistory);
                    }
                    return {
                        traffic,
                        selectedInterface,
                        history,
                        loading: false,
                        error: ""
                    };
                });
            },
            fail: (data) => this.setState({error: data && data.msg ? data.msg : "读取流量统计失败", loading: false}),
            completed: () => {
                this.#pending = false;
            }
        });
    }

    #onSelectInterface(nextInterface) {
        this.setState((prev) => {
            const history = [];
            if (prev.traffic && prev.traffic.available) {
                const metrics = this.#resolveDisplayMetrics(prev.traffic, nextInterface);
                history.push({rx: metrics.rxRate, tx: metrics.txRate});
            }
            return {selectedInterface: nextInterface, history};
        });
    }

    #checkDomain() {
        const domain = this.state.domain.trim();
        if (!domain || this.#checking) {
            if (!domain) this.$helper.warning("请输入网站域名或 URL。");
            return;
        }
        this.#checking = true;
        this.setState({checking: true, check: null});
        this.$http.sendPost({
            url: this.$config.apis.comm_proxy_check,
            data: {domain},
            success: (check) => this.setState({check: check || null}),
            fail: (data) => this.setState({error: data && data.msg ? data.msg : "网站规则预判失败"}),
            completed: () => {
                this.#checking = false;
                this.setState({checking: false});
            }
        });
    }

    #copyMac(mac) {
        if (!mac) return;
        const done = () => this.$helper.success(`已复制 MAC: ${mac}`);
        if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
            navigator.clipboard.writeText(mac).then(done).catch(() => this.#fallbackCopy(mac, done));
            return;
        }
        this.#fallbackCopy(mac, done);
    }

    #fallbackCopy(text, onDone) {
        try {
            const area = document.createElement("textarea");
            area.value = text;
            area.setAttribute("readonly", "");
            area.style.position = "fixed";
            area.style.opacity = "0";
            document.body.appendChild(area);
            area.select();
            document.execCommand("copy");
            document.body.removeChild(area);
            onDone();
        } catch {
            this.$helper.warning(`请手动复制: ${text}`);
        }
    }

    #formatBytes(value) {
        const bytes = Math.max(0, Number(value) || 0);
        if (bytes < 1024) return `${bytes.toFixed(0)} B`;
        const units = ["KB", "MB", "GB", "TB"];
        let amount = bytes;
        let index = -1;
        do {
            amount /= 1024;
            index++;
        } while (amount >= 1024 && index < units.length - 1);
        return `${amount.toFixed(amount >= 100 ? 0 : amount >= 10 ? 1 : 2)} ${units[index]}`;
    }

    #formatKB(value) {
        return this.#formatBytes((Number(value) || 0) * 1024);
    }

    #formatRate(value) {
        return `${this.#formatBytes(value)}/s`;
    }

    #decisionLabel(decision) {
        if (decision === "proxy") return "代理出站";
        if (decision === "direct") return "直连出站";
        if (decision === "block") return "阻断";
        return "无法判断";
    }

    #pressureInfo(pressure) {
        if (pressure === "critical") return {text: "内存告急", cls: "critical"};
        if (pressure === "warn") return {text: "内存偏紧", cls: "warn"};
        return {text: "状态正常", cls: "normal"};
    }

    #renderTrendChart(history) {
        const width = 600;
        const height = 130;
        const padX = 8;
        const padTop = 14;
        const padBottom = 10;
        const innerW = width - padX * 2;
        const innerH = height - padTop - padBottom;

        let maxRate = 1024;
        for (const item of history) {
            if (item.rx > maxRate) maxRate = item.rx;
            if (item.tx > maxRate) maxRate = item.tx;
        }
        maxRate *= 1.15;

        const buildPoints = (getter) => {
            if (history.length === 0) return "";
            if (history.length === 1) {
                const y = (padTop + innerH - (getter(history[0]) / maxRate) * innerH).toFixed(1);
                return `${padX},${y} ${width - padX},${y}`;
            }
            const step = innerW / (history.length - 1);
            return history.map((item, idx) => {
                const x = (padX + idx * step).toFixed(1);
                const ratio = Math.min(1, Math.max(0, getter(item) / maxRate));
                const y = (padTop + innerH - ratio * innerH).toFixed(1);
                return `${x},${y}`;
            }).join(" ");
        };

        const rxPoints = buildPoints((item) => item.rx);
        const txPoints = buildPoints((item) => item.tx);
        const rxArea = rxPoints ? `${padX},${padTop + innerH} ${rxPoints} ${width - padX},${padTop + innerH}` : "";

        return <div className="traffic-chart-card">
            <div className="traffic-chart-head">
                <div className="traffic-chart-legend">
                    <span className="legend-item rx"><i/>下载速率</span>
                    <span className="legend-item tx"><i/>上传速率</span>
                </div>
                <span className="traffic-chart-peak">峰值上限 {this.#formatRate(maxRate)}</span>
            </div>
            <svg className="traffic-chart-svg" viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" aria-label="实时流量趋势图">
                <line className="traffic-grid-line" x1={padX} y1={padTop} x2={width - padX} y2={padTop}/>
                <line className="traffic-grid-line" x1={padX} y1={padTop + innerH / 2} x2={width - padX} y2={padTop + innerH / 2}/>
                <line className="traffic-grid-line" x1={padX} y1={padTop + innerH} x2={width - padX} y2={padTop + innerH}/>
                {rxArea && <polygon className="traffic-area rx" points={rxArea}/>}
                {rxPoints && <polyline className="traffic-line rx" points={rxPoints}/>}
                {txPoints && <polyline className="traffic-line tx" points={txPoints}/>}
            </svg>
        </div>;
    }

    render() {
        const traffic = this.state.traffic || {};
        const interfaces = Array.isArray(traffic.interfaces) ? traffic.interfaces : [];
        const idleCount = interfaces.filter((item) => item.idle).length;
        const visibleInterfaces = this.state.showIdleInterfaces ? interfaces : interfaces.filter((item) => !item.idle);
        const activeMetrics = this.#resolveDisplayMetrics(traffic, this.state.selectedInterface);
        const devices = Array.isArray(traffic.devices) ? traffic.devices : [];
        const memory = traffic.memory;
        const check = this.state.check;

        const memPercent = memory && memory.total_kb > 0
            ? Math.min(100, Math.max(0, Math.round(((memory.total_kb - memory.available_kb) / memory.total_kb) * 100)))
            : 0;
        const pressure = memory ? this.#pressureInfo(memory.pressure) : null;

        return <section className="feature-stack monitor-stack mb-item">
            <div className="feature-panel monitor-panel">
                <div className="panel-title monitor-panel-title">
                    <span className="title-icon traffic-icon"/>
                    <h3>流量监控</h3>
                    <span className={`monitor-live-state ${this.state.paused ? "paused" : "live"}`}>
                        {this.state.paused ? "已暂停" : "每 3 秒采样"}
                    </span>
                </div>
                <p className="feature-note monitor-note">默认以主出口接口统计实时吞吐，避免同一份数据在 WAN/桥接/LAN 口之间重复叠加。</p>
                {this.state.error && <div className="monitor-error">{this.state.error}</div>}

                <div className="monitor-toolbar">
                    <label className="monitor-filter-label">
                        <span>观测接口</span>
                        <select className="feature-input monitor-filter" value={this.state.selectedInterface} onChange={(e) => this.#onSelectInterface(e.target.value)}>
                            <option value="auto">主出口（自动：{traffic.primary_interface || "检测中"}）</option>
                            {interfaces.filter((item) => !item.idle || item.name === this.state.selectedInterface).map((item) => (
                                <option key={item.name} value={item.name}>
                                    {item.name}{item.label ? ` · ${item.label}` : ""}
                                </option>
                            ))}
                        </select>
                    </label>
                    <div className="monitor-toolbar-actions">
                        <label className="traffic-idle-toggle">
                            <input type="checkbox" checked={this.state.showIdleInterfaces} onChange={(e) => this.setState({showIdleInterfaces: e.target.checked})}/>
                            <span>显示空闲接口 ({idleCount})</span>
                        </label>
                        <button type="button" className="node-action" onClick={() => this.#togglePause()}>
                            {this.state.paused ? "继续采样" : "暂停"}
                        </button>
                        <button type="button" className="node-action" disabled={this.state.resetting} onClick={() => this.#resetTraffic()}>
                            {this.state.resetting ? "重置中…" : "重置统计"}
                        </button>
                    </div>
                </div>

                <div className="traffic-metrics">
                    <div className="traffic-metric traffic-down"><span className="traffic-metric-label">下载速率</span><strong>{traffic.available ? this.#formatRate(activeMetrics.rxRate) : "--"}</strong><small>累计 {traffic.available ? this.#formatBytes(activeMetrics.rxBytes) : "--"}</small></div>
                    <div className="traffic-metric traffic-up"><span className="traffic-metric-label">上传速率</span><strong>{traffic.available ? this.#formatRate(activeMetrics.txRate) : "--"}</strong><small>累计 {traffic.available ? this.#formatBytes(activeMetrics.txBytes) : "--"}</small></div>
                    <div className="traffic-metric"><span className="traffic-metric-label">当前观测</span><strong>{traffic.interval_ms ? `${(traffic.interval_ms / 1000).toFixed(1)} s` : "首次采样"}</strong><small>{activeMetrics.label}</small></div>
                </div>

                {this.#renderTrendChart(this.state.history)}

                <div className="traffic-scope-note">
                    {traffic.note || "等待路由器接口计数。"}
                    {traffic.reset_at ? ` 统计起点：${new Date(traffic.reset_at).toLocaleTimeString()}。` : ""}
                </div>
                <div className="traffic-table-wrap">
                    <table className="traffic-table">
                        <thead><tr><th>接口</th><th>下载</th><th>上传</th><th>当前速率</th></tr></thead>
                        <tbody>
                            {visibleInterfaces.length === 0 && <tr><td colSpan="4" className="traffic-empty">暂无活跃接口数据</td></tr>}
                            {visibleInterfaces.map((item) => {
                                const isPrimary = item.name === traffic.primary_interface;
                                return <tr key={item.name} className={item.idle ? "traffic-row-idle" : ""}>
                                    <td>
                                        <div className="traffic-iface-cell">
                                            <code>{item.name}</code>
                                            {item.label && <span className={`traffic-role-badge role-${item.role || "other"}`}>{item.label}</span>}
                                            {isPrimary && <span className="traffic-role-badge primary">主出口</span>}
                                        </div>
                                    </td>
                                    <td>{this.#formatBytes(item.rx_bytes)}</td>
                                    <td>{this.#formatBytes(item.tx_bytes)}</td>
                                    <td><span className="traffic-rate">↓ {this.#formatRate(item.rx_rate)}</span><span className="traffic-rate">↑ {this.#formatRate(item.tx_rate)}</span></td>
                                </tr>;
                            })}
                        </tbody>
                    </table>
                </div>
            </div>

            <div className="feature-panel monitor-panel">
                <div className="panel-title monitor-panel-title">
                    <span className="title-icon traffic-icon"/>
                    <h3>局域网设备代理流量</h3>
                    <span className={`monitor-live-state ${traffic.device_accounting ? "live" : "paused"}`}>
                        {!traffic.devices_available ? "不可用" : (traffic.device_accounting ? "按连接字节统计" : "仅活跃连接数")}
                    </span>
                </div>
                <div className="traffic-scope-note">
                    {traffic.device_note || "正在读取局域网连接与 DHCP 设备映射。"} 速率与累计仅统计走代理的流量（直连仅计入连接数）。
                    {traffic.reset_at ? ` 统计起点：${new Date(traffic.reset_at).toLocaleTimeString()}。` : ""}
                </div>
                <div className="traffic-table-wrap">
                    <table className="traffic-table traffic-device-table">
                        <thead><tr><th>设备</th><th>MAC（点击复制）</th><th>代理速率</th><th>代理累计</th><th>活跃连接</th></tr></thead>
                        <tbody>
                            {devices.length === 0 && <tr><td colSpan="5" className="traffic-empty">{traffic.devices_available ? "当前暂无检测到设备外网活跃连接" : "当前固件未提供 conntrack 连接表"}</td></tr>}
                            {devices.map((dev) => <tr key={dev.ip}>
                                <td>
                                    <div className="traffic-device-name">{dev.name || dev.ip}</div>
                                    {dev.name && <div className="traffic-device-sub"><code>{dev.ip}</code></div>}
                                </td>
                                <td>
                                    {dev.mac ? (
                                        <button type="button" className="traffic-mac-btn" title="点击复制 MAC，可用于设备控制设直连" onClick={() => this.#copyMac(dev.mac)}>
                                            <code>{dev.mac}</code>
                                        </button>
                                    ) : <span className="traffic-muted">--</span>}
                                </td>
                                <td>
                                    {traffic.device_accounting ? (
                                        <React.Fragment>
                                            <span className="traffic-rate">↓ {this.#formatRate(dev.proxy_rx_rate)}</span>
                                            <span className="traffic-rate">↑ {this.#formatRate(dev.proxy_tx_rate)}</span>
                                        </React.Fragment>
                                    ) : <span className="traffic-muted">--</span>}
                                </td>
                                <td>
                                    {traffic.device_accounting ? (
                                        <React.Fragment>
                                            <span className="traffic-rate">↓ {this.#formatBytes(dev.proxy_rx_bytes)}</span>
                                            <span className="traffic-rate">↑ {this.#formatBytes(dev.proxy_tx_bytes)}</span>
                                        </React.Fragment>
                                    ) : <span className="traffic-muted">--</span>}
                                </td>
                                <td>
                                    <div className="traffic-conn-badges">
                                        <span className={`traffic-conn-pill proxy${dev.proxy_conns > 0 ? " active" : ""}`}>代理 {dev.proxy_conns}</span>
                                        <span className="traffic-conn-pill direct">直连 {dev.direct_conns}</span>
                                    </div>
                                </td>
                            </tr>)}
                        </tbody>
                    </table>
                </div>
            </div>

            {memory && memory.available && <div className="feature-panel monitor-panel">
                <div className="panel-title monitor-panel-title">
                    <span className="title-icon traffic-icon"/>
                    <h3>路由器内存状态</h3>
                    <span className={`memory-pressure-badge ${pressure.cls}`}>{pressure.text}</span>
                </div>
                <div className="memory-overview">
                    <div className="memory-overview-head">
                        <span>可用内存 <strong>{this.#formatKB(memory.available_kb)}</strong> / 总计 {this.#formatKB(memory.total_kb)}</span>
                        <span>已占用 {memPercent}%</span>
                    </div>
                    <div className="memory-bar-track">
                        <div className={`memory-bar-fill ${pressure.cls}`} style={{width: `${memPercent}%`}}/>
                    </div>
                    <div className="memory-kv-row">
                        <span>空闲 MemFree：{this.#formatKB(memory.free_kb)}</span>
                        <span>Shmem（/tmp）：{this.#formatKB(memory.shmem_kb)}</span>
                        <span>不可回收 Slab：{this.#formatKB(memory.sunreclaim_kb)} / {this.#formatKB(memory.slab_kb)}</span>
                    </div>
                </div>
                {Array.isArray(memory.processes) && memory.processes.length > 0 && <div className="memory-proc-grid">
                    {memory.processes.map((proc) => <div key={proc.name} className={`memory-proc-card${proc.alive ? "" : " down"}`}>
                        <div className="memory-proc-head">
                            <strong>{proc.name}</strong>
                            <span className={`memory-proc-state ${proc.alive ? "up" : "down"}`}>{proc.alive ? "运行中" : "未运行"}</span>
                        </div>
                        <div className="memory-proc-rss">{proc.alive ? this.#formatKB(proc.rss_kb) : "--"}</div>
                        <small>{proc.alive ? `${proc.threads} 线程` : "未检测到进程"}</small>
                    </div>)}
                </div>}
            </div>}

            <div className="feature-panel monitor-panel proxy-check-panel">
                <div className="panel-title monitor-panel-title"><span className="title-icon route-icon"/><h3>网站是否走代理？</h3></div>
                <p className="feature-note monitor-note">输入域名后按当前总体模式和已生成的 sing-box 域名规则预判。设备/MAC/IP 访问控制仍可能改变最终路径。</p>
                <div className="proxy-check-form">
                    <input className="feature-input" value={this.state.domain} placeholder="例如 www.example.com 或 https://example.com" onChange={(e) => this.setState({domain: e.target.value, check: null})} onKeyDown={(e) => { if (e.key === "Enter") this.#checkDomain(); }}/>
                    <button className="save-button" disabled={this.state.checking} onClick={() => this.#checkDomain()}>{this.state.checking ? "判断中…" : "按规则判断"}</button>
                </div>
                {check && <div className={`proxy-check-result ${check.decision || "unknown"}`}>
                    <div className="proxy-check-result-head"><strong>{this.#decisionLabel(check.decision)}</strong><span>{check.domain}</span></div>
                    <div className="proxy-check-result-body">{check.reason}</div>
                    {check.outbound && <div className="proxy-check-result-meta">出站：<code>{check.outbound}</code> · 模式：{check.mode}</div>}
                    <div className="proxy-check-result-hint">这是配置预判，不是从目标网站回传的证明。要做端到端确认，请在局域网设备访问外网 IP 检测站，并同时观察本页流量与实时日志。</div>
                </div>}
                <div className="proxy-guide">
                    <strong>建议的确认顺序</strong>
                    <ol><li>主页状态显示“运行中”，并确认当前节点与模式。</li><li>需要所有非局域网流量代理时选择“全局代理”；大陆白名单模式按中国 IP/域名直连，其余代理；GFW 黑名单模式只代理 GFW/黑名单命中流量。</li><li>访问目标网站时观察下载/上传速率，再在实时日志中查找目标域名（开启 sing-box 连接日志后更完整）。</li></ol>
                </div>
            </div>
        </section>;
    }
}

export default TrafficMonitor;
