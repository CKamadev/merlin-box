/*
 * # merlin-box - A sing-box + smartdns routing and proxy script solution for ASUSWRT-Merlin routers.
 * # Copyright (C) 2026 LandDuck <https://github.com/LandDuck/>
 * #
 * # This program is free software: you can redistribute it and/or modify
 * # it under the terms of the GNU General Public License as published by
 * # the Free Software Foundation, either version 3 of the License, or
 * # (at your option) any later version.
 */

import AccessControl from "./AccessControl";
import DomainControl from "./DomainControl";
import DeviceControl from "./DeviceControl";

/**
 * PolicyControl 将访问、域名、设备三类策略收进一个可切换的工作区。
 * 子页面保持挂载，避免用户在不同策略页之间切换时丢失编辑内容。
 */
class PolicyControl extends React.Component {
    constructor(props) {
        super(props);
        this.state = {current: "access"};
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
            aria-controls={`policy-control-panel-${key}`}
            className={`merged-control-tab${active ? " active" : ""}`}
            onClick={() => this.#selectTab(key)}
        >{label}</button>;
    }

    render() {
        return <section className="merged-control-page mb-item policy-control">
            <div className="merged-control-header">
                <span className="merged-control-icon policy-icon" aria-hidden="true"/>
                <div className="merged-control-copy">
                    <span className="merged-control-eyebrow">分流策略</span>
                    <h2>访问与设备控制</h2>
                    <p>统一管理访问例外、域名规则和设备级代理策略。</p>
                </div>
            </div>
            <div className="merged-control-tabs" role="tablist" aria-label="策略控制类别">
                {this.#renderTab("access", "访问控制")}
                {this.#renderTab("domain", "域名控制")}
                {this.#renderTab("device", "设备控制")}
            </div>
            <div className="merged-control-panels">
                <div id="policy-control-panel-access" role="tabpanel" hidden={this.state.current !== "access"}>
                    <AccessControl/>
                </div>
                <div id="policy-control-panel-domain" role="tabpanel" hidden={this.state.current !== "domain"}>
                    <DomainControl/>
                </div>
                <div id="policy-control-panel-device" role="tabpanel" hidden={this.state.current !== "device"}>
                    <DeviceControl/>
                </div>
            </div>
        </section>;
    }
}

export default PolicyControl;
