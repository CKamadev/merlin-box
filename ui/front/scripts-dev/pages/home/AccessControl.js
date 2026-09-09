/**
 * AccessControl：fancyss 风格的默认访问策略和例外规则。
 * source 支持 MAC、IP 或 CIDR；MAC 规则由路由器 mangle 链处理，IP/CIDR
 * 规则同时写入 sing-box route，保证透明代理和 SOCKS 入站行为一致。
 */
class AccessControl extends React.Component {
    constructor(props) {
        super(props);
        this.state = {
            defaultMode: "proxy",
            runtimeMode: "rule",
            rules: [],
            name: "",
            source: "",
            mode: "direct",
            ports: "all",
            enabled: true,
            busy: false
        };
    }

    componentDidMount() {
        this.#load();
    }

    #load() {
        this.$http.sendPost({
            url: this.$config.apis.comm_getAccessControl,
            success: (data) => this.setState({
                defaultMode: data && data.default_mode === "direct" ? "direct" : "proxy",
                runtimeMode: data && ["rule", "gfw", "global", "direct"].includes(data.mode) ? data.mode : "rule",
                rules: (data && data.rules) || []
            })
        });
    }

    #resetRule() {
        this.setState({name: "", source: "", mode: "direct", ports: "all", enabled: true});
    }

    #validateRule() {
        if (!this.state.source.trim()) {
            this.$helper.error("请填写设备 MAC、IP 或 CIDR。");
            return false;
        }
        const ports = this.state.ports.trim().toLowerCase();
        if (ports !== "all") {
            const valid = ports.split(",").every((value) => {
                const port = Number(value.trim());
                return Number.isInteger(port) && port >= 1 && port <= 65535;
            });
            if (!valid) {
                this.$helper.error("端口应为 all，或 1-65535 的逗号分隔列表。");
                return false;
            }
        }
        return true;
    }

    #addRule() {
        if (!this.#validateRule()) return;
        const rule = {
            id: `rule-${Date.now()}`,
            name: this.state.name.trim() || this.state.source.trim(),
            source: this.state.source.trim(),
            mode: this.state.mode,
            ports: this.state.ports.trim().toLowerCase() || "all",
            enabled: this.state.enabled
        };
        this.setState({rules: [...this.state.rules, rule]});
        this.#resetRule();
    }

    #removeRule(id) {
        this.setState({rules: this.state.rules.filter((rule) => rule.id !== id)});
    }

    #toggleRule(id) {
        this.setState({rules: this.state.rules.map((rule) => rule.id === id ? {...rule, enabled: !rule.enabled} : rule)});
    }

    #save() {
        this.setState({busy: true});
        this.$http.sendPost({
            url: this.$config.apis.comm_saveAccessControl,
            data: {default_mode: this.state.defaultMode, rules: this.state.rules},
            success: () => this.$helper.success("访问控制已保存，重启代理后生效。"),
            completed: () => this.setState({busy: false})
        });
    }

    #runtimeHint() {
        switch (this.state.runtimeMode) {
            case "gfw":
                return " 当前为 GFW 黑名单模式，未命中 GFW/黑名单的流量默认直连。";
            case "global":
                return " 当前为全局代理模式，未命中阻断规则的流量使用当前节点。";
            case "direct":
                return " 当前为全局直连模式，整体不会接管代理流量。";
            default:
                return " 当前为大陆白名单模式，未命中规则的流量默认按上方策略处理。";
        }
    }

    render() {
        return <section className="feature-stack mb-item">
            <div className="feature-panel">
                <div className="panel-title"><span className="title-icon access-icon"/><h3>默认访问策略</h3></div>
                <div className="feature-form-grid">
                    <label className="feature-wide">未命中例外规则时
                        <select className="feature-input" value={this.state.defaultMode} onChange={(e) => this.setState({defaultMode: e.target.value})}>
                            <option value="proxy">全部设备/地址走代理</option>
                            <option value="direct">全部设备/地址直连</option>
                        </select>
                    </label>
                </div>
                <p className="feature-note">黑白名单和访问控制规则按“更具体的规则优先”使用；MAC 规则作用于透明代理流量，IP/CIDR 规则也会同步到 sing-box。{this.#runtimeHint()}</p>
            </div>

            <div className="feature-panel">
                <div className="panel-title"><span className="title-icon access-icon"/><h3>例外规则</h3></div>
                <div className="feature-form-grid access-rule-form">
                    <label>名称<input className="feature-input" value={this.state.name} placeholder="例如：电视直连" onChange={(e) => this.setState({name: e.target.value})}/></label>
                    <label>来源（MAC/IP/CIDR）<input className="feature-input" value={this.state.source} placeholder="AA:BB:CC:DD:EE:FF 或 192.168.50.20" onChange={(e) => this.setState({source: e.target.value})}/></label>
                    <label>动作<select className="feature-input" value={this.state.mode} onChange={(e) => this.setState({mode: e.target.value})}><option value="direct">直连</option><option value="proxy">代理</option></select></label>
                    <label>端口<input className="feature-input" value={this.state.ports} placeholder="all 或 80,443" onChange={(e) => this.setState({ports: e.target.value})}/></label>
                </div>
                <div className="feature-checks"><label><input type="checkbox" checked={this.state.enabled} onChange={(e) => this.setState({enabled: e.target.checked})}/> 添加后启用</label></div>
                <div className="feature-actions"><button className="save-button secondary" onClick={() => this.#addRule()}>添加规则</button></div>
                <div className="access-rule-list">
                    {this.state.rules.length === 0 && <div className="feature-empty">尚未添加例外规则。</div>}
                    {this.state.rules.map((rule) => <div className={`access-rule-card${rule.enabled ? "" : " disabled"}`} key={rule.id}>
                        <div className="access-rule-main">
                            <div className="subscription-name">{rule.name || rule.source}</div>
                            <div className="subscription-meta">{rule.source} · {rule.ports || "all"} · {rule.mode === "proxy" ? "代理" : "直连"}</div>
                        </div>
                        <div className="subscription-actions">
                            <button className="node-action" onClick={() => this.#toggleRule(rule.id)}>{rule.enabled ? "停用" : "启用"}</button>
                            <button className="node-action" onClick={() => this.#removeRule(rule.id)}>删除</button>
                        </div>
                    </div>)}
                </div>
                <div className="feature-actions"><button className="save-button" disabled={this.state.busy} onClick={() => this.#save()}>保存访问控制</button></div>
                <p className="feature-note">保存只写入配置并生成规则文件，不会自动重启；请在状态页手动重启，或使用“同步并重启”。</p>
            </div>
        </section>;
    }
}

export default AccessControl;
