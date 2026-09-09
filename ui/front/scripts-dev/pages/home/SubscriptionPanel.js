/**
 * SubscriptionPanel：订阅地址、同步策略和节点替换管理。
 * 订阅地址只发送给已登录的 merlin-box 后端，不写入前端构建产物。
 */
class SubscriptionPanel extends React.Component {
    constructor(props) {
        super(props);
        this.state = {
            profiles: [],
            editing: null,
            name: "",
            url: "",
            interval: 24,
            fetchMode: "auto",
            enabled: true,
            autoApply: true,
            autoRestart: false,
            busy: false
        };
    }

    componentDidMount() {
        this.#load();
    }

    #load() {
        this.$http.sendPost({
            url: this.$config.apis.comm_getSubscriptions,
            success: (profiles) => this.setState({profiles: profiles || []})
        });
    }

    #resetEditor() {
        this.setState({editing: null, name: "", url: "", interval: 24, fetchMode: "auto", enabled: true, autoApply: true, autoRestart: false});
    }

    #edit(profile) {
        this.setState({
            editing: profile.id,
            name: profile.name || "",
            url: profile.url || "",
            interval: profile.update_interval_hours || 24,
            fetchMode: profile.fetch_mode || "auto",
            enabled: profile.enabled !== false,
            autoApply: profile.auto_apply !== false,
            autoRestart: profile.auto_restart === true
        });
        window.scrollTo({top: 0, behavior: "smooth"});
    }

    #save() {
        if (!this.state.name.trim() || !this.state.url.trim()) {
            this.$helper.error("请填写订阅名称和 HTTP(S) 地址。");
            return;
        }
        const interval = Number(this.state.interval);
        if (!Number.isInteger(interval) || interval < 1 || interval > 720) {
            this.$helper.error("更新间隔应为 1-720 小时。");
            return;
        }
        this.setState({busy: true});
        this.$http.sendPost({
            url: this.$config.apis.comm_saveSubscription,
            data: {
                id: this.state.editing || "",
                name: this.state.name.trim(),
                url: this.state.url.trim(),
                enabled: this.state.enabled,
                update_interval_hours: interval,
                fetch_mode: this.state.fetchMode,
                auto_apply: this.state.autoApply,
                auto_restart: this.state.autoRestart
            },
            success: () => {
                this.$helper.success("订阅配置已保存。");
                this.#resetEditor();
                this.#load();
            },
            completed: () => this.setState({busy: false})
        });
    }

    #refresh(profile, restart) {
        const text = restart ? "同步后将重启代理服务，确定继续吗？" : "同步订阅并替换该订阅产生的节点，确定继续吗？";
        this.$helper.showAlertLayer({
            title: "同步订阅",
            content: text,
            onCancel: () => this.$helper.warning("已取消同步。"),
            onOk: () => {
                this.$http.sendPost({
                    url: this.$config.apis.comm_refreshSubscription,
                    data: {id: profile.id, apply_config: true, restart},
                    success: (result) => {
                        this.$helper.success(`同步完成：新增 ${result.added || 0} 个节点，移除 ${result.removed || 0} 个节点。`);
                        this.#load();
                    }
                });
            }
        });
    }

    #delete(profile) {
        this.$helper.showAlertLayer({
            title: "删除订阅",
            content: "删除订阅会同时删除它产生的节点，确定继续吗？",
            onCancel: () => this.$helper.warning("已取消删除。"),
            onOk: () => this.$http.sendPost({
                url: this.$config.apis.comm_deleteSubscription,
                data: {id: profile.id},
                success: () => {
                    this.$helper.success("订阅及其节点已删除。");
                    if (this.state.editing === profile.id) this.#resetEditor();
                    this.#load();
                }
            })
        });
    }

    #formatTime(timestamp) {
        if (!timestamp) return "从未";
        return new Date(timestamp * 1000).toLocaleString();
    }

    render() {
        return <section className="feature-stack mb-item">
            <div className="feature-panel">
                <div className="panel-title"><span className="title-icon subscription-icon"/><h3>{this.state.editing ? "编辑订阅" : "新增订阅"}</h3></div>
                <div className="feature-form-grid">
                    <label>名称<input className="feature-input" value={this.state.name} placeholder="例如：主机场" onChange={(e) => this.setState({name: e.target.value})}/></label>
                    <label className="feature-wide">订阅地址<input className="feature-input" value={this.state.url} placeholder="https://example.com/subscribe/..." onChange={(e) => this.setState({url: e.target.value})}/></label>
                    <label>更新间隔（小时）<input className="feature-input" type="number" min="1" max="720" value={this.state.interval} onChange={(e) => this.setState({interval: e.target.value})}/></label>
                    <label>拉取方式<select className="feature-input" value={this.state.fetchMode} onChange={(e) => this.setState({fetchMode: e.target.value})}><option value="auto">自动（优先代理）</option><option value="direct">直连</option><option value="proxy">通过本机 SOCKS5</option></select></label>
                </div>
                <div className="feature-checks">
                    <label><input type="checkbox" checked={this.state.enabled} onChange={(e) => this.setState({enabled: e.target.checked})}/> 启用定时刷新</label>
                    <label><input type="checkbox" checked={this.state.autoApply} onChange={(e) => this.setState({autoApply: e.target.checked})}/> 刷新后生成 sing-box 配置</label>
                    <label><input type="checkbox" checked={this.state.autoRestart} onChange={(e) => this.setState({autoRestart: e.target.checked})}/> 定时刷新后自动重启代理</label>
                </div>
                <div className="feature-actions">
                    <button className="save-button" disabled={this.state.busy} onClick={() => this.#save()}>{this.state.editing ? "保存修改" : "添加订阅"}</button>
                    {this.state.editing && <button className="save-button secondary" onClick={() => this.#resetEditor()}>取消编辑</button>}
                </div>
                <p className="feature-note">默认不会因保存订阅而重启服务；手动同步可选择是否立即重启。订阅地址会保存在路由器本地数据库。</p>
            </div>

            <div className="feature-panel">
                <div className="panel-title"><span className="title-icon subscription-icon"/><h3>订阅列表</h3><button className="node-refresh" onClick={() => this.#load()}>刷新</button></div>
                {this.state.profiles.length === 0 && <div className="feature-empty">尚未添加订阅。添加后可自动解析 AnyTLS、SS、VMess、VLESS、Trojan、Hysteria2 和 Clash YAML。</div>}
                <div className="subscription-list">
                    {this.state.profiles.map(profile => <div className={`subscription-card${profile.enabled ? "" : " disabled"}`} key={profile.id}>
                        <div className="subscription-main">
                            <div className="subscription-name">{profile.name}</div>
                            <div className="subscription-url">{profile.url}</div>
                            <div className="subscription-meta">节点 {profile.node_count || 0} · 间隔 {profile.update_interval_hours || 24} 小时 · 上次成功 {this.#formatTime(profile.last_updated)}</div>
                            {profile.last_error && <div className="subscription-error">最近错误：{profile.last_error}</div>}
                        </div>
                        <div className="subscription-actions">
                            <button className="node-action primary" onClick={() => this.#refresh(profile, false)}>同步并应用</button>
                            <button className="node-action" onClick={() => this.#refresh(profile, true)}>同步并重启</button>
                            <button className="node-action" onClick={() => this.#edit(profile)}>编辑</button>
                            <button className="node-action" onClick={() => this.#delete(profile)}>删除</button>
                        </div>
                    </div>)}
                </div>
            </div>
        </section>;
    }
}

export default SubscriptionPanel;
