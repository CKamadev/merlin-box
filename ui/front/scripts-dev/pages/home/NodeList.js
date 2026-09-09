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
 * NodeList
 */
class NodeList extends React.Component {

    /**
     * 构造方法
     * @param props
     */
    constructor(props) {
        super(props);
        this.state = {
            nodeList: [],
            filter: "",
            showDisabled: true,
            selectedTag: "",
            connectingTag: "",
            pingingTag: "",
            pingResults: {},
            batchPinging: false,
            sourceTab: "all",
            webUrl: "https://www.google.com/generate_204",
            webTesting: false,
            webResult: null
        };
    }

    /**
     * 第一次挂载后
     */
    componentDidMount() {
        this.#loadNodeList();
    }

    /**
     * 组件卸载
     */
    componentWillUnmount() {

    }

    /**
     * 弹出添加节点弹窗
     */
    #addNode() {
        this.$helper.showAddNodeDialog({
            onOk: () => {
                this.#loadNodeList();
                return true;
            }
        });
    }

    /**
     * 加载节点列表
     */
    #loadNodeList() {
        this.$http.sendPost({
            url: this.$config.apis.comm_loadNodeList,
            success: (res) => {
                const nodeList = Array.isArray(res) ? res : [];
                const currentDefault = nodeList.find((node) => node && node.is_default === true);
                const sourceKeys = this.#sourceTabs(nodeList).map((tab) => tab.key);
                this.setState({
                    nodeList,
                    selectedTag: this.state.selectedTag && nodeList.some((node) => node && node.tag === this.state.selectedTag)
                        ? this.state.selectedTag
                        : currentDefault ? currentDefault.tag : "",
                    sourceTab: this.state.sourceTab === "all" || sourceKeys.includes(this.state.sourceTab) ? this.state.sourceTab : "all"
                });
            }
        });
    }

    #sourceKey(node) {
        if (node && node.source_id) return `subscription:${node.source_id}`;
        return "manual";
    }

    #sourceLabel(node) {
        if (node && node.source_name) return node.source_name;
        if (node && node.source_id) return `订阅 ${node.source_id}`;
        return "手动节点";
    }

    #sourceTabs(nodes = this.state.nodeList) {
        const tabs = [{key: "all", label: "全部", count: nodes.length}];
        const groups = new Map();
        (nodes || []).forEach((node) => {
            if (!node) return;
            const key = this.#sourceKey(node);
            if (!groups.has(key)) groups.set(key, {key, label: this.#sourceLabel(node), count: 0});
            groups.get(key).count += 1;
        });
        return tabs.concat(Array.from(groups.values()));
    }

    #filteredNodes() {
        const needle = this.state.filter.trim().toLowerCase();
        return this.state.nodeList.filter((node) => {
            if (!node) return false;
            if (!this.state.showDisabled && node.enabled === false) return false;
            if (this.state.sourceTab !== "all" && this.#sourceKey(node) !== this.state.sourceTab) return false;
            if (!needle) return true;
            return [node.name, node.server, node.type, node.source_name, node.source_id].filter(Boolean).join(" ").toLowerCase().includes(needle);
        });
    }

    /**
     * 只在本地选择节点，不立即修改路由器配置。
     * @param {string} tag
     */
    #selectNode(tag) {
        const node = this.state.nodeList.find((item) => item && item.tag === tag);
        if (!node || node.enabled === false || this.state.connectingTag) return;
        this.setState({selectedTag: tag});
    }

    /**
     * 保存默认节点；只有代理原本在运行时才重启使其生效。
     * @param {string} tag
     * @param {boolean} wasRunning
     */
    #saveSelectedNode(tag, wasRunning) {
        this.$http.sendPost({
            url: this.$config.apis.comm_setDefaultNode,
            data: {tag},
            success: () => {
                if (!wasRunning) {
                    this.$helper.success("节点已保存；代理当前未运行，未自动启动。请回主页手动启动。");
                    this.#loadNodeList();
                    this.setState({connectingTag: ""});
                    return;
                }
                this.$http.sendPost({
                    url: this.$config.apis.comm_restart,
                    success: () => {
                        this.$helper.success("已提交连接请求，正在使用当前模式连接该节点。");
                        this.#loadNodeList();
                    },
                    fail: (data) => {
                        this.$helper.error(data && data.msg ? data.msg : "节点已保存，但代理重启失败，请到主页重试。");
                        return true;
                    },
                    completed: () => this.setState({connectingTag: ""})
                });
            },
            fail: (data) => {
                this.setState({connectingTag: ""});
                this.$helper.error(data && data.msg ? data.msg : "设置节点失败。");
                return true;
            }
        });
    }

    /**
     * 将选中的节点设为默认节点。代理已停止时只保存配置，不会被意外启动。
     */
    #connectSelectedNode() {
        const tag = this.state.selectedTag;
        const node = this.state.nodeList.find((item) => item && item.tag === tag);
        if (!node || node.enabled === false || this.state.connectingTag) return;

        this.$helper.showAlertLayer({
            title: "确认连接",
            content: `确认连接到“${node.name || node.tag}”？代理运行中会沿用当前总体模式重启；如果代理已停止，只保存节点，不会自动启动。`,
            onCancel: () => {
                this.$helper.warning("已取消连接节点操作。");
            },
            onOk: () => {
                this.setState({connectingTag: tag});
                this.$http.sendPost({
                    url: this.$config.apis.comm_status,
                    success: (status) => this.#saveSelectedNode(tag, status && Number(status.status) === 1),
                    // 无法确认运行状态时采用更安全的行为：只保存，不自动启动。
                    fail: () => this.#saveSelectedNode(tag, false)
                });
            }
        });
    }

    /**
     * 删除节点
     * @param {string} tag
     */
    #deleteNode(tag) {
        this.$helper.showAlertLayer({
            title: "操作提示",
            content: "确认删除该节点？",
            onCancel: () => {
                this.$helper.warning("已取消删除节点操作。");
            },
            onOk: () => {
                this.$http.sendPost({
                    url: this.$config.apis.comm_deleteNode,
                    data: {tag},
                    success: () => {
                        this.$helper.success('删除成功');
                        this.#loadNodeList();
                    }
                });
            },
        });
    }

    #setEnabled(node, enabled) {
        this.$http.sendPost({
            url: this.$config.apis.comm_setNodeEnabled,
            data: {tag: node.tag, enabled},
            success: () => {
                this.$helper.success(enabled ? "节点已启用" : "节点已停用");
                this.#loadNodeList();
            }
        });
    }

    /**
     * 从路由器本机测试节点 TCP 建连延迟。
     * 不发送代理认证数据，只验证节点地址和端口可达性。
     */
    #pingNode(node) {
        if (!node || !node.tag || this.state.pingingTag || this.state.batchPinging) return;
        const tag = node.tag;
        this.setState((prev) => ({
            pingingTag: tag,
            pingResults: {...prev.pingResults, [tag]: {state: "loading"}}
        }));
        this.$http.sendPost({
            url: this.$config.apis.comm_pingNode,
            data: {tag},
            success: (result) => {
                this.setState((prev) => ({
                    pingResults: {...prev.pingResults, [tag]: {
                        state: "success",
                        latency: result && Number.isFinite(result.latency) ? result.latency : "--"
                    }}
                }));
            },
            fail: (data) => {
                this.setState((prev) => ({
                    pingResults: {...prev.pingResults, [tag]: {
                        state: "error",
                        error: data && data.msg ? data.msg : "测试失败"
                    }}
                }));
                return true;
            },
            completed: () => this.setState({pingingTag: ""})
        });
    }

    #pingAll() {
        if (this.state.pingingTag || this.state.batchPinging) return;
        const nodes = this.#filteredNodes().filter((node) => node && node.enabled !== false && node.tag);
        if (nodes.length === 0) {
            this.$helper.warning("当前筛选没有可测试的启用节点。");
            return;
        }
        const tags = nodes.map((node) => node.tag);
        this.setState((prev) => {
            const pingResults = {...prev.pingResults};
            tags.forEach((tag) => pingResults[tag] = {state: "loading"});
            return {batchPinging: true, pingResults};
        });
        this.$http.sendPost({
            url: this.$config.apis.comm_pingNodes,
            data: {tags},
            success: (result) => {
                const results = result && Array.isArray(result.results) ? result.results : [];
                this.setState((prev) => {
                    const pingResults = {...prev.pingResults};
                    results.forEach((item) => {
                        if (!item || !item.tag) return;
                        pingResults[item.tag] = item.success
                            ? {state: "success", latency: item.latency}
                            : {state: "error", error: item.error || "测试失败"};
                    });
                    return {pingResults};
                });
                const passed = results.filter((item) => item && item.success).length;
                this.$helper.success(`批量 Ping 完成：${passed}/${tags.length} 个节点可达。`);
            },
            fail: (data) => {
                this.$helper.error(data && data.msg ? data.msg : "批量 Ping 失败。" );
                return true;
            },
            completed: () => this.setState({batchPinging: false})
        });
    }

    #webLatency(node) {
        if (this.state.webTesting) return;
        const defaultNode = this.state.nodeList.find((item) => item && item.is_default === true);
        if (node && !node.is_default) {
            this.$helper.warning("网页延迟测试使用当前默认节点，请先确认连接到该节点。");
            return;
        }
        if (!defaultNode) {
            this.$helper.warning("请先选择并确认一个默认节点。");
            return;
        }
        const url = this.state.webUrl.trim() || "https://www.google.com/generate_204";
        this.setState({webTesting: true, webResult: {state: "loading", url}});
        this.$http.sendPost({
            url: this.$config.apis.comm_webLatency,
            data: {tag: defaultNode.tag, url, use_proxy: true},
            success: (result) => {
                this.setState({webResult: {
                    state: "success",
                    url: result && result.url ? result.url : url,
                    latency: result && Number.isFinite(result.latency) ? result.latency : "--",
                    note: result && result.note ? result.note : ""
                }});
                this.$helper.success(`网页延迟 ${result && result.latency !== undefined ? result.latency : "--"} ms。`);
            },
            fail: (data) => {
                const error = data && data.msg ? data.msg : "网页延迟测试失败。";
                this.setState({webResult: {state: "error", url, error}});
                this.$helper.error(error);
                return true;
            },
            completed: () => this.setState({webTesting: false})
        });
    }

    #editNode(node) {
        this.$helper.showNodeEditDialog({
            node,
            onOk: (updated) => {
                this.$http.sendPost({
                    url: this.$config.apis.comm_updateNode,
                    data: {old_tag: node.tag, data: JSON.stringify(updated)},
                    success: () => {
                        this.$helper.success("节点已更新，重启代理后生效。");
                        this.#loadNodeList();
                    }
                });
            }
        });
    }

    /**
     * 渲染单张节点卡片
     */
    #renderCard(node) {
        const isDefault = node.is_default === true;
        const enabled = node.enabled !== false;
        const isSelected = this.state.selectedTag === node.tag;
        const ping = this.state.pingResults[node.tag];
        const pingText = !ping || ping.state === "loading"
            ? (ping && ping.state === "loading" ? "Ping 测试中…" : "尚未测试")
            : ping.state === "success" ? `TCP Ping ${ping.latency} ms` : ping.error;
        return <div key={node.tag} className={`node-card${isDefault ? ' node-active' : ''}${isSelected ? ' node-selected' : ''}${enabled ? '' : ' node-disabled'}`}>
            <label className="node-card-select">
                <div className="node-top">
                    <div className="node-heading">
                        <div className={`node-icon${isDefault ? ' active' : ''}`}>
                            <span/>
                        </div>
                        <div className="tags">
                            {isDefault && <span className="node-tag">默认</span>}
                            {isSelected && !isDefault && <span className="node-tag node-tag-selected">待连接</span>}
                            {node.type && <span className="node-tag">{node.type}</span>}
                            <span className="node-tag node-tag-source">{this.#sourceLabel(node)}</span>
                            {!enabled && <span className="node-tag node-tag-muted">停用</span>}
                        </div>
                    </div>
                    <span className="node-select-control">
                        <input
                            type="radio"
                            name="merlinbox-node-selection"
                            value={node.tag}
                            checked={isSelected}
                            disabled={!enabled || this.state.connectingTag !== ""}
                            onChange={() => this.#selectNode(node.tag)}
                        />
                        <span>选择</span>
                    </span>
                </div>
                <div className="node-name">{node.name}</div>
                <div className="node-ip">{node.server}</div>
                {node.source_id && <div className="node-source-line">来源：{node.source_name || node.source_id}</div>}
                <div className={`node-ping${ping && ping.state ? ` ${ping.state}` : ""}`}>{pingText}</div>
            </label>
            <div className="node-actions">
                <button className="node-action ping-action" disabled={this.state.pingingTag !== "" || this.state.batchPinging} onClick={() => this.#pingNode(node)}>
                    {ping && ping.state === "loading" ? "测试中…" : "Ping"}
                </button>
                <button className="node-action web-action" disabled={!isDefault || this.state.webTesting || this.state.batchPinging} title={!isDefault ? "网页测试使用当前默认节点" : "测试当前默认节点访问网页的延迟"} onClick={() => this.#webLatency(node)}>
                    {this.state.webTesting && isDefault ? "Web 测试中…" : "Web"}
                </button>
                <button className="node-action" onClick={() => this.#setEnabled(node, !enabled)}>
                    {enabled ? "停用" : "启用"}
                </button>
                <button className="node-action" onClick={() => this.#editNode(node)}>
                    编辑
                </button>
                <button className="node-action" onClick={() => this.#deleteNode(node.tag)}>
                    删除
                </button>
            </div>
        </div>;
    }

    /**
     * 渲染方法
     * @return
     */
    render() {
        return <section className="node-network  mb-item">
            <div className="section-title">
                <span className="section-icon"/>
                <h2>节点列表</h2>
            </div>
            <div className="node-toolbar">
                <input className="node-filter" value={this.state.filter} placeholder="搜索节点名称、地址或类型" onChange={(e) => this.setState({filter: e.target.value})}/>
                <label className="node-filter-toggle"><input type="checkbox" checked={this.state.showDisabled} onChange={(e) => this.setState({showDisabled: e.target.checked})}/> 显示停用节点</label>
                <button className="node-refresh node-batch-button" disabled={this.state.batchPinging || this.state.pingingTag !== ""} onClick={() => this.#pingAll()}>{this.state.batchPinging ? "Ping 测试中…" : "一键 Ping"}</button>
                <input className="node-web-url" value={this.state.webUrl} placeholder="网页测试地址（默认 Google 204）" onChange={(e) => this.setState({webUrl: e.target.value})}/>
                <button className="node-refresh node-web-button" disabled={this.state.webTesting || this.state.batchPinging} onClick={() => this.#webLatency()}>{this.state.webTesting ? "Web 测试中…" : "Web 延迟"}</button>
                <button className="node-refresh" onClick={() => this.#loadNodeList()}>刷新列表</button>
            </div>
            <div className="node-source-tabs" role="tablist" aria-label="订阅来源">
                {this.#sourceTabs().map((tab) => <button key={tab.key} role="tab" aria-selected={this.state.sourceTab === tab.key} className={`node-source-tab${this.state.sourceTab === tab.key ? " active" : ""}`} onClick={() => this.setState({sourceTab: tab.key})}>{tab.label} <span>{tab.count}</span></button>)}
            </div>
            {this.state.webResult && <div className={`node-web-result ${this.state.webResult.state}`}>
                {this.state.webResult.state === "loading" && `正在通过默认节点测试 ${this.state.webResult.url}…`}
                {this.state.webResult.state === "success" && `网页延迟：${this.state.webResult.latency} ms · ${this.state.webResult.url}${this.state.webResult.note ? ` · ${this.state.webResult.note}` : ""}`}
                {this.state.webResult.state === "error" && `网页测试失败：${this.state.webResult.error}`}
            </div>}
            <div className="node-selection-bar">
                <div className="node-selection-copy">
                    <span className="node-selection-label">待连接节点</span>
                    <strong>{(this.state.nodeList.find((node) => node && node.tag === this.state.selectedTag) || {}).name || "请选择一个可用节点"}</strong>
                    <span className="node-selection-hint">运行中按当前模式重启；已停止则只保存节点</span>
                </div>
                <button
                    className="node-connect-button"
                    disabled={!this.state.selectedTag || this.state.connectingTag !== ""}
                    onClick={() => this.#connectSelectedNode()}
                >
                    {this.state.connectingTag ? "连接中…" : "确认连接"}
                </button>
            </div>
            <div className="node-list">
                {this.#filteredNodes().map(node => this.#renderCard(node))}
                {this.#filteredNodes().length === 0 && <div className="node-empty">当前来源或搜索条件下没有节点。</div>}
                <div className="node-add" onClick={() => {
                    this.#addNode();
                }}>
                    <div className="add-icon">
                        <span/>
                    </div>
                    <div>
                        添加节点
                    </div>
                </div>
            </div>
        </section>
    }
}

export default NodeList
