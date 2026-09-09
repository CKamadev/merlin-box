/**
 * 实时日志：轮询后端返回的各个运行日志尾部，不在浏览器中读取本地文件。
 */
class LiveLog extends React.Component {
    #timer = null;
    #pending = false;
    #logRef = null;

    constructor(props) {
        super(props);
        this.state = {
            entries: [],
            selectedSource: "all",
            paused: false,
            loading: true,
            error: "",
            generatedAt: 0,
            singboxLogEnabled: false,
            singboxLogLevel: ""
        };
    }

    componentDidMount() {
        this.#load();
        this.#timer = setInterval(() => {
            if (!this.state.paused) this.#load();
        }, 1800);
    }

    componentDidUpdate(prevProps, prevState) {
        if (prevState.entries !== this.state.entries && !this.state.paused && this.#logRef) {
            this.#logRef.scrollTop = this.#logRef.scrollHeight;
        }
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
            url: this.$config.apis.comm_runtime_log,
            success: (data) => {
                this.setState({
                    entries: Array.isArray(data && data.entries) ? data.entries : [],
                    generatedAt: data && data.generated_at ? data.generated_at : 0,
                    singboxLogEnabled: data && data.singbox_log_enabled === true,
                    singboxLogLevel: data && data.singbox_log_level ? data.singbox_log_level : "",
                    error: "",
                    loading: false
                });
            },
            fail: (data) => {
                this.setState({error: data && data.msg ? data.msg : "读取实时日志失败", loading: false});
            },
            completed: () => {
                this.#pending = false;
            }
        });
    }

    #formatTime(timestamp) {
        if (!timestamp) return "尚未采样";
        return new Date(timestamp).toLocaleTimeString();
    }

    #visibleEntries() {
        if (this.state.selectedSource === "all") return this.state.entries;
        return this.state.entries.filter((entry) => entry.source === this.state.selectedSource);
    }

    render() {
        const entries = this.#visibleEntries();
        const sources = this.state.entries;
        return <section className="feature-stack monitor-stack mb-item">
            <div className="feature-panel monitor-panel">
                <div className="panel-title monitor-panel-title">
                    <span className="title-icon log-icon"/>
                    <h3>实时日志</h3>
                    <span className={`monitor-live-state ${this.state.paused ? "paused" : "live"}`}>
                        {this.state.paused ? "已暂停" : "每 1.8 秒刷新"}
                    </span>
                </div>
                <p className="feature-note monitor-note">显示 merlin-box 操作输出以及核心日志文件的最近尾部；内容只读，不会修改路由器配置。</p>
                {!this.state.singboxLogEnabled && <div className="monitor-warning">sing-box 连接日志当前关闭，因此只能看到启动、错误等运行输出；如需目标域名明细，请在确认存储空间后开启 sing-box 日志并重启代理。</div>}
                {this.state.singboxLogEnabled && <div className="monitor-ok">sing-box 日志已开启（{this.state.singboxLogLevel || "默认级别"}），连接明细会随核心实际输出出现。</div>}
                <div className="monitor-toolbar">
                    <label className="monitor-filter-label">日志源
                        <select className="feature-input monitor-filter" value={this.state.selectedSource} onChange={(e) => this.setState({selectedSource: e.target.value})}>
                            <option value="all">全部日志</option>
                            {sources.map((entry) => <option key={entry.source} value={entry.source}>{entry.label}</option>)}
                        </select>
                    </label>
                    <div className="monitor-toolbar-actions">
                        <span className="monitor-updated">最后更新 {this.#formatTime(this.state.generatedAt)}</span>
                        <button className="node-refresh" onClick={() => this.#load()} disabled={this.#pending}>立即刷新</button>
                        <button className="node-action" onClick={() => this.setState({paused: !this.state.paused})}>{this.state.paused ? "继续刷新" : "暂停刷新"}</button>
                    </div>
                </div>
                {this.state.error && <div className="monitor-error">{this.state.error}</div>}
                <div className="monitor-log-grid" ref={(element) => { this.#logRef = element; }}>
                    {entries.length === 0 && <div className="feature-empty">暂无可显示的日志。代理启动后，脚本和核心输出会出现在这里。</div>}
                    {entries.map((entry) => <article className={`monitor-log-source ${entry.available ? "available" : "unavailable"}`} key={entry.source}>
                        <div className="monitor-log-source-head">
                            <strong>{entry.label}</strong>
                            <span>{entry.available ? "已读取" : "暂无文件"}</span>
                        </div>
                        <pre>{entry.content || "暂无内容"}</pre>
                    </article>)}
                </div>
            </div>
        </section>;
    }
}

export default LiveLog;
