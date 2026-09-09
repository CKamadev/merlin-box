/**
 * 主页快速选择：当前节点与总体运行模式。
 * 这里只保存配置，不自动重启代理，避免切换下拉框时突然中断已有连接。
 */
class QuickSelect extends React.Component {
    constructor(props) {
        super(props);
        this.state = {
            nodes: [],
            selectedTag: "",
            mode: "rule",
            loading: true,
            busyNode: false,
            busyMode: false
        };
    }

    componentDidMount() {
        this.#loadNodes();
        this.#loadMode();
    }

    #loadNodes() {
        this.setState({loading: true});
        this.$http.sendPost({
            url: this.$config.apis.comm_loadNodeList,
            success: (nodes) => {
                const list = Array.isArray(nodes) ? nodes : [];
                const enabled = list.filter((node) => node && node.enabled !== false);
                const current = enabled.find((node) => node.is_default === true) || enabled[0];
                this.setState({
                    nodes: list,
                    selectedTag: current ? current.tag : "",
                    loading: false
                });
            },
            completed: () => this.setState({loading: false})
        });
    }

    #loadMode() {
        this.$http.sendPost({
            url: this.$config.apis.comm_getAccessControl,
            success: (data) => {
				const mode = data && ["rule", "gfw", "global", "direct"].includes(data.mode) ? data.mode : "rule";
                this.setState({mode});
            }
        });
    }

    #selectNode(tag) {
        if (!tag || tag === this.state.selectedTag || this.state.busyNode) return;
        this.setState({busyNode: true});
        this.$http.sendPost({
            url: this.$config.apis.comm_setDefaultNode,
            data: {tag},
            success: () => {
                this.setState({selectedTag: tag});
                this.$helper.warning("节点已切换，重启代理后生效。");
            },
            completed: () => this.setState({busyNode: false})
        });
    }

    #selectMode(mode) {
		if (!["rule", "gfw", "global", "direct"].includes(mode) || mode === this.state.mode || this.state.busyMode) return;
        this.setState({busyMode: true});
        this.$http.sendPost({
            url: this.$config.apis.comm_setRuntimeMode,
            data: {mode},
            success: () => {
                this.setState({mode});
                this.$helper.warning("运行模式已切换，重启代理后生效。");
            },
            completed: () => this.setState({busyMode: false})
        });
    }

    render() {
        const nodes = this.state.nodes.filter((node) => node && node.enabled !== false);
        return <section className="quick-select mb-item">
            <div className="quick-select-header">
                <div>
                    <div className="section-title"><span className="section-icon"/><h2>快速选择</h2></div>
                    <p className="quick-select-description">从主页选择当前代理节点和总体运行模式。</p>
                </div>
                <button className="quick-select-refresh" disabled={this.state.loading} onClick={() => this.#loadNodes()}>刷新</button>
            </div>
            <div className="quick-select-grid">
                <label className="quick-select-field">当前节点
                    <select value={this.state.selectedTag} disabled={this.state.loading || this.state.busyNode || nodes.length === 0} onChange={(e) => this.#selectNode(e.target.value)}>
                        {nodes.length === 0 && <option value="">暂无可用节点</option>}
                        {nodes.map((node) => <option key={node.tag} value={node.tag}>{node.name || node.tag}</option>)}
                    </select>
                </label>
                <label className="quick-select-field">总体运行模式
                    <select value={this.state.mode} disabled={this.state.busyMode} onChange={(e) => this.#selectMode(e.target.value)}>
						<option value="rule">大陆白名单（中国地址直连，其余代理）</option>
						<option value="gfw">GFW 黑名单（仅命中 GFW/黑名单代理，其余直连）</option>
                        <option value="global">全局代理（非局域网流量走当前节点）</option>
                        <option value="direct">全局直连（不接管局域网代理）</option>
                    </select>
                </label>
            </div>
            <p className="quick-select-note">切换只保存配置，不会立即中断连接；请在下方状态面板点击“重启代理”后生效。</p>
        </section>;
    }
}

export default QuickSelect;
