/*
 * # merlin-box - A sing-box + smartdns routing and proxy script solution for ASUSWRT-Merlin routers.
 * # Copyright (C) 2026 LandDuck <https://github.com/LandDuck/>
 * #
 * # This program is free software: you can redistribute it and/or modify
 * # it under the terms of the GNU General Public License as published by
 * # the Free Software Foundation, either version 3 of the License, or
 * # (at your option) any later version.
 */

import IPControl from "./IPControl";

/**
 * IPRoutingControl 将 IPv4/IPv6 例外规则收进同一个入口，减少主导航的横向拥挤。
 * 两个面板都保持挂载，切换版本时不会丢失尚未保存的编辑内容。
 */
class IPRoutingControl extends React.Component {
    constructor(props) {
        super(props);
        this.state = {current: "ipv4"};
    }

    #selectTab(current) {
        this.setState({current});
    }

    #renderTab(key, label) {
        const active = this.state.current === key;
        return <button
            type="button"
            role="tab"
            aria-selected={active}
            aria-controls={`ip-control-panel-${key}`}
            className={`merged-control-tab${active ? " active" : ""}`}
            onClick={() => this.#selectTab(key)}
        >{label}</button>;
    }

    render() {
        return <section className="merged-control-page mb-item ip-routing-control">
            <div className="merged-control-header">
                <span className="merged-control-icon ip-icon" aria-hidden="true"/>
                <div className="merged-control-copy">
                    <span className="merged-control-eyebrow">网络范围</span>
                    <h2>IP 地址控制</h2>
                    <p>在一个入口中维护 IPv4 与 IPv6 的直连、代理例外规则。</p>
                </div>
            </div>
            <div className="merged-control-tabs" role="tablist" aria-label="IP 地址版本">
                {this.#renderTab("ipv4", "IPv4")}
                {this.#renderTab("ipv6", "IPv6")}
            </div>
            <div className="merged-control-panels">
                <div id="ip-control-panel-ipv4" role="tabpanel" hidden={this.state.current !== "ipv4"}>
                    <IPControl
                        title="IPv4 控制"
                        version="ipv4"
                        getConfigApi={this.$config.apis.comm_getIP4ControlConfig}
                        saveConfigApi={this.$config.apis.comm_saveIP4ControlConfig}
                    />
                </div>
                <div id="ip-control-panel-ipv6" role="tabpanel" hidden={this.state.current !== "ipv6"}>
                    <IPControl
                        title="IPv6 控制"
                        version="ipv6"
                        getConfigApi={this.$config.apis.comm_getIP6ControlConfig}
                        saveConfigApi={this.$config.apis.comm_saveIP6ControlConfig}
                    />
                </div>
            </div>
        </section>;
    }
}

export default IPRoutingControl;
