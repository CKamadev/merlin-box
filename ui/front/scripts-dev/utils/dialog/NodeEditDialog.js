import DialogBase from "./DialogBase";

/**
 * NodeEditDialog 提供一个面向高级用户的原始 JSON 编辑器，覆盖订阅解析器
 * 已支持但手工表单尚未提供的 VMess/VLESS 等节点类型。
 */
class NodeEditDialog extends DialogBase {
    #config = null;

    constructor(props) {
        super(props);
        this.#config = props.config || {};
        const node = this.#config.node || {};
        this.state = Object.assign(this.state, {
            value: JSON.stringify(node, null, 2),
            error: ""
        });
    }

    #submit() {
        let value;
        try {
            value = JSON.parse(this.state.value);
        } catch (error) {
            this.setState({error: "JSON 格式不正确，请检查逗号、引号和括号。"});
            return false;
        }
        if (!value || typeof value !== "object" || Array.isArray(value)) {
            this.setState({error: "节点内容必须是 JSON 对象。"});
            return false;
        }
        if (!String(value.type || "").trim() || !String(value.tag || "").trim()) {
            this.setState({error: "节点必须包含 type 和 tag。"});
            return false;
        }
        if (this.#config.onOk) {
            return this.#config.onOk(value);
        }
        return true;
    }

    render() {
        return <div className="ns-layer node-edit-layer">
            <div className={`nlc ${this.state.show ? "show" : ""}`}>
                <div className="nlc-inner">
                    <div className="title">编辑节点 JSON</div>
                    <div className="content">
                        <p className="node-edit-help">可修改 type、tag、server 及协议字段。保存前会校验 JSON；默认节点、启用状态和订阅归属在未明确修改时保持不变。</p>
                        <textarea className={`node-edit-textarea${this.state.error ? " error" : ""}`} value={this.state.value} onChange={(e) => this.setState({value: e.target.value, error: ""})}/>
                        {this.state.error && <div className="node-edit-error">{this.state.error}</div>}
                    </div>
                    <div className="btn">
                        <a href="#" className="btn btn-cancel hover-btn" onClick={(e) => { e.preventDefault(); e.stopPropagation(); this.$helper.closeLayer(null, true, this.#config._elId); }}>取消</a>
                        <a href="#" className="btn btn-ok hover-btn" onClick={(e) => { e.preventDefault(); e.stopPropagation(); if (this.$helper.allowClick("node-edit-ok")) { const result = this.#submit(); if (result !== false) this.$helper.closeLayer(null, true, this.#config._elId); } }}>保存</a>
                    </div>
                </div>
            </div>
        </div>;
    }
}

export default NodeEditDialog;
