/**
 * 规则来源检查和手动更新。
 * 更新不会启动/重启代理，避免用户在编辑其他配置时突然中断网络连接。
 */
class RuleMaintenance extends React.Component {
    constructor(props) {
        super(props);
        this.state = {
            sources: [],
            checking: false,
            updating: "",
            error: "",
            lastUpdate: null
        };
    }

    componentDidMount() {
        this.#checkSources();
    }

    #checkSources() {
        if (this.state.checking) return;
        this.setState({checking: true, error: ""});
        this.$http.sendPost({
            url: this.$config.apis.comm_checkRuleSources,
            success: (data) => {
                this.setState({
                    sources: Array.isArray(data && data.sources) ? data.sources : [],
                    error: ""
                });
            },
            fail: (data) => {
                this.setState({error: data && data.msg ? data.msg : "检查规则来源失败"});
                return true;
            },
            completed: () => this.setState({checking: false})
        });
    }

    #confirmUpdate(group) {
        const isRules = group === "rules";
        const title = isRules ? "更新规则" : "更新黑白名单";
        const content = isRules
			? "将检查并更新中国 IPv4、IPv6、域名规则和 GFW 域名列表，然后重建配置。<br><br><strong>本次不会启动或重启代理。</strong>如果代理正在运行，请回到主页确认后手动重启，新的规则才会完整加载。"
            : "将检查并更新 fancyss 兼容的域名白名单和黑名单，然后重建配置。<br><br><strong>本次不会启动或重启代理。</strong>已有的自定义域名黑名单和屏蔽列表不会被覆盖。";
        this.$helper.showAlertLayer({
            title,
            content,
            onCancel: () => this.$helper.warning("已取消更新。"),
            onOk: () => this.#runUpdate(group)
        });
    }

    #runUpdate(group) {
        if (this.state.updating) return false;
        this.setState({updating: group, error: "", lastUpdate: null});
        this.$http.sendPost({
            url: group === "rules" ? this.$config.apis.comm_updateRules : this.$config.apis.comm_updateRuleLists,
            success: (data) => {
                this.setState({
                    sources: Array.isArray(data && data.sources) ? data.sources : this.state.sources,
                    lastUpdate: data || null,
                    error: data && data.warning ? data.warning : ""
                });
                if (data && data.warning) {
                    this.$helper.warning("规则文件已更新，但配置重建出现警告。请查看页面提示。");
                } else {
                    this.$helper.success(`${group === "rules" ? "规则" : "黑白名单"}更新完成，未启动或重启代理。`);
                }
            },
            fail: (data) => {
                this.setState({error: data && data.msg ? data.msg : "更新规则失败"});
                return true;
            },
            completed: () => this.setState({updating: ""})
        });
        return true;
    }

    #groupSources(group) {
        return this.state.sources.filter((source) => source.group === group);
    }

    #sourceStatus(source) {
        if (this.state.checking) return {className: "checking", label: "检查中"};
        if (!source || !source.method || source.method === "未连接") return {className: "unknown", label: "尚未检查"};
        return source.available
            ? {className: "available", label: "可用"}
            : {className: "unavailable", label: "不可用"};
    }

    #methodLabel(method) {
        switch (method) {
            case "direct": return "路由器直连";
            case "socks5": return "本机 SOCKS5";
            case "direct+socks5": return "直连与 SOCKS5 均失败";
            default: return method || "未连接";
        }
    }

    #formatTime(timestamp) {
        if (!timestamp) return "未检查";
        return new Date(timestamp).toLocaleString();
    }

    #renderSource(source) {
        const status = this.#sourceStatus(source);
        return <article className={`rule-source-card ${status.className}`} key={source.key}>
            <div className="rule-source-card-head">
                <div className="rule-source-label">{source.label}</div>
                <span className={`rule-source-status ${status.className}`} aria-label={`来源状态：${status.label}`}>{status.label}</span>
            </div>
            <code className="rule-source-url" title={source.url}>{source.url}</code>
            <div className="rule-source-meta">
                <span>目标文件：{source.target}</span>
                <span>方式：{this.#methodLabel(source.method)}</span>
                <span>有效行：{source.lines || 0}</span>
                <span>检查：{this.#formatTime(source.checked_at)}</span>
            </div>
            {source.message && <p className="rule-source-message">{source.message}</p>}
        </article>;
    }

    render() {
        const rules = this.#groupSources("rules");
        const lists = this.#groupSources("lists");
        const updatedFiles = this.state.lastUpdate && Array.isArray(this.state.lastUpdate.updated_files)
            ? this.state.lastUpdate.updated_files.join("、")
            : "";
        return <section className="feature-stack mb-item rule-maintenance">
            <div className="feature-panel">
                <div className="panel-title">
                    <span className="title-icon rules-icon"/>
                    <h3>规则维护</h3>
                    <span className={`rule-maintenance-state ${this.state.checking ? "checking" : ""}`} aria-live="polite">
                        {this.state.checking ? "正在检查来源" : "手动更新"}
                    </span>
                </div>
                <p className="feature-note rule-update-note">来源检查由路由器执行。只有所有来源可用且内容校验通过才会写入；更新会重建配置，但不会自动启动或重启代理。</p>
                <div className="rule-maintenance-actions">
                    <button type="button" className="node-action primary" disabled={!!this.state.updating || this.state.checking} onClick={() => this.#confirmUpdate("rules")}>
                        {this.state.updating === "rules" ? "更新中…" : "更新规则"}
                    </button>
                    <button type="button" className="node-action primary" disabled={!!this.state.updating || this.state.checking} onClick={() => this.#confirmUpdate("lists")}>
                        {this.state.updating === "lists" ? "更新中…" : "更新黑白名单"}
                    </button>
                    <button type="button" className="node-action" disabled={!!this.state.updating || this.state.checking} onClick={() => this.#checkSources()}>
                        检查来源
                    </button>
                </div>
                {this.state.error && <div className="rule-update-error" role="alert">{this.state.error}</div>}
                {this.state.lastUpdate && <div className="rule-update-result" role="status">
                    <strong>本次已更新：</strong> {updatedFiles || "规则文件"}。配置{this.state.lastUpdate.config_applied ? "已重建" : "重建失败"}，请按需手动重启代理。
                </div>}
            </div>

            <div className="feature-panel">
                <div className="panel-title"><span className="title-icon rules-icon"/><h3>来源状态</h3><span className="rule-source-count">{this.state.sources.length} 个来源</span></div>
                <div className="rule-source-group">
                    <h4>核心规则</h4>
                    <div className="rule-source-list">{rules.length ? rules.map((source) => this.#renderSource(source)) : <div className="feature-empty">点击“检查来源”查看路由器实际可访问状态。</div>}</div>
                </div>
                <div className="rule-source-group">
                    <h4>fancyss 兼容黑白名单</h4>
                    <div className="rule-source-list">{lists.length ? lists.map((source) => this.#renderSource(source)) : <div className="feature-empty">尚未读取来源状态。</div>}</div>
                </div>
            </div>
        </section>;
    }
}

export default RuleMaintenance;
