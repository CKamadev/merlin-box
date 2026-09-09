/**
 * 流量监控与网站出站预判。
 * 接口流量来自路由器 /proc/net/dev；域名检查来自当前 sing-box 规则。
 */
class TrafficMonitor extends React.Component {
    #timer = null;
    #pending = false;
    #checking = false;

    constructor(props) {
        super(props);
        this.state = {
            traffic: null,
            loading: true,
            error: "",
            domain: "",
            check: null,
            checking: false
        };
    }

    componentDidMount() {
        this.#load();
        this.#timer = setInterval(() => this.#load(), 2000);
    }

    componentWillUnmount() {
        if (this.#timer) {
            clearInterval(this.#timer);
            this.#timer = null;
        }
    }

    #load() {
        if (this.#pending) return;
        this.#pending = true;
        this.$http.sendPost({
            url: this.$config.apis.comm_traffic_stats,
            success: (data) => this.setState({traffic: data || null, loading: false, error: ""}),
            fail: (data) => this.setState({error: data && data.msg ? data.msg : "读取流量统计失败", loading: false}),
            completed: () => {
                this.#pending = false;
            }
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

    #formatRate(value) {
        return `${this.#formatBytes(value)}/s`;
    }

    #decisionLabel(decision) {
        if (decision === "proxy") return "代理出站";
        if (decision === "direct") return "直连出站";
        if (decision === "block") return "阻断";
        return "无法判断";
    }

    render() {
        const traffic = this.state.traffic || {};
        const interfaces = Array.isArray(traffic.interfaces) ? traffic.interfaces : [];
        const check = this.state.check;
        return <section className="feature-stack monitor-stack mb-item">
            <div className="feature-panel monitor-panel">
                <div className="panel-title monitor-panel-title">
                    <span className="title-icon traffic-icon"/>
                    <h3>流量监控</h3>
                    <span className="monitor-live-state live">每 2 秒采样</span>
                </div>
                <p className="feature-note monitor-note">用路由器网络接口计数显示实时吞吐；它包含直连和代理流量，用于确认网络是否有数据流动。</p>
                {this.state.error && <div className="monitor-error">{this.state.error}</div>}
                <div className="traffic-metrics">
                    <div className="traffic-metric traffic-up"><span className="traffic-metric-label">下载速率</span><strong>{traffic.available ? this.#formatRate(traffic.rx_rate) : "--"}</strong><small>累计 {traffic.available ? this.#formatBytes(traffic.rx_bytes) : "--"}</small></div>
                    <div className="traffic-metric traffic-down"><span className="traffic-metric-label">上传速率</span><strong>{traffic.available ? this.#formatRate(traffic.tx_rate) : "--"}</strong><small>累计 {traffic.available ? this.#formatBytes(traffic.tx_bytes) : "--"}</small></div>
                    <div className="traffic-metric"><span className="traffic-metric-label">采样间隔</span><strong>{traffic.interval_ms ? `${(traffic.interval_ms / 1000).toFixed(1)} s` : "首次采样"}</strong><small>{traffic.generated_at ? new Date(traffic.generated_at).toLocaleTimeString() : "等待数据"}</small></div>
                </div>
                <div className="traffic-scope-note">{traffic.note || "等待路由器接口计数。"}</div>
                <div className="traffic-table-wrap">
                    <table className="traffic-table">
                        <thead><tr><th>接口</th><th>下载</th><th>上传</th><th>当前速率</th></tr></thead>
                        <tbody>
                            {interfaces.length === 0 && <tr><td colSpan="4" className="traffic-empty">暂无接口数据</td></tr>}
                            {interfaces.map((item) => <tr key={item.name}><td><code>{item.name}</code></td><td>{this.#formatBytes(item.rx_bytes)}</td><td>{this.#formatBytes(item.tx_bytes)}</td><td><span className="traffic-rate">↓ {this.#formatRate(item.rx_rate)}</span><span className="traffic-rate">↑ {this.#formatRate(item.tx_rate)}</span></td></tr>)}
                        </tbody>
                    </table>
                </div>
            </div>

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
