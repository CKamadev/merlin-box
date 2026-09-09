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

import Status from "./Status";
import QuickSelect from "./QuickSelect";
import NodeList from "./NodeList";
import BaseConfig from "./BaseConfig";
import Copyright from "../comm/Copyright";
import SubscriptionPanel from "./SubscriptionPanel";
import LiveLog from "./LiveLog";
import TrafficMonitor from "./TrafficMonitor";
import RuleMaintenance from "./RuleMaintenance";
import IPRoutingControl from "./IPRoutingControl";
import PolicyControl from "./PolicyControl";

/**
 * ManagerPanel
 */
class Main extends React.Component {

    /**
     * 构造方法
     * @param props
     */
    constructor(props) {
        super(props);
        const savedTheme = this.$storage && this.$storage.get("theme");
        this.state = {
            current: "base", //当前选中的 tab
            theme: savedTheme === "light" ? "light" : "dark"
        };
    }

    componentDidMount() {
        this.#applyTheme(this.state.theme);
    }

    componentDidUpdate(prevProps, prevState) {
        if (prevState.theme !== this.state.theme) {
            this.#applyTheme(this.state.theme);
        }
    }

    #applyTheme(theme) {
        const nextTheme = theme === "light" ? "light" : "dark";
        document.documentElement.setAttribute("data-theme", nextTheme);
        if (this.$storage) {
            this.$storage.set("theme", nextTheme);
        }
    }

    #toggleTheme() {
        this.setState({theme: this.state.theme === "light" ? "dark" : "light"});
    }

    /**
     * 退出登录
     */
    #logout() {
        this.$http.sendPost({
            url: this.$config.apis.comm_logout,
            success: () => {
                //刷新页面
                window.location.reload();
            }
        });
    }

    /**
     * 修改密码
     */
    #changePassword() {
        this.$helper.showChangePwdLayer();
    }

    /**
     * 渲染方法
     * @returns
     */
    render() {
        //const status = <Status key={"status"}/>;
        //const nodeList = <NodeList key={"nodeList"}/>;
        //const baseConfig = <BaseConfig key={"baseConfig"}/>;
        //const copyright = <Copyright key={"copyright"}/>;
        let content = null;
        switch (this.state.current) {
            case "base":
                content = <BaseConfig key={"baseConfig"}/>;
                break;
            case "node":
                content = <NodeList key={"nodeList"}/>;
                break;
            case "subscription":
                content = <SubscriptionPanel key={"subscription"}/>;
                break;
            case "rules":
                content = <RuleMaintenance key={"ruleMaintenance"}/>;
                break;
            case "ip":
                content = <IPRoutingControl key={"ipRoutingControl"}/>;
                break;
            case "policy":
                content = <PolicyControl key={"policyControl"}/>;
                break;
            case "log":
                content = <LiveLog key={"liveLog"}/>;
                break;
            case "traffic":
                content = <TrafficMonitor key={"trafficMonitor"}/>;
                break;
            default:
                content = <BaseConfig key={"baseConfig"}/>;
        }

        return <div className="tab-group">
            <div className="hero-header" key={"hero-header"}>
                <h1 className="hero-title">
                    Merlin-box-UI
                </h1>
                <p className="hero-description">
                    基于 ASUSWRT-Merlin 路由器环境的 sing-box + smartdns 分流代理脚本方案。
                </p>
                <div className="hero-actions">
                    <button
                        type="button"
                        className="theme-toggle"
                        aria-label={this.state.theme === "light" ? "切换到夜间模式" : "切换到日间模式"}
                        aria-pressed={this.state.theme === "light"}
                        onClick={() => this.#toggleTheme()}
                    >
                        <span className="theme-toggle-icon" aria-hidden="true"/>
                        {this.state.theme === "light" ? "夜间模式" : "日间模式"}
                    </button>
                    <a href="javascript:void(0);" className={"logout-btn change-pwd-btn"} onClick={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        this.#changePassword();
                    }}>修改密码</a>
                    <a href="javascript:void(0);" className={"logout-btn"} onClick={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        this.#logout();
                    }}>退出登录</a>
                </div>
            </div>
            <div className="tab-bar">
                <a href="javascript:void(0);" className={this.state.current === "base" ? "active" : ""} onClick={() =>
                    this.setState({current: "base"})
                }>基础配置</a>
                <a href="javascript:void(0);" className={this.state.current === "node" ? "active" : ""} onClick={() =>
                    this.setState({current: "node"})
                }>节点管理</a>
                <a href="javascript:void(0);" className={this.state.current === "subscription" ? "active" : ""} onClick={() =>
                    this.setState({current: "subscription"})
                }>订阅管理</a>
                <a href="javascript:void(0);" className={this.state.current === "rules" ? "active" : ""} onClick={() =>
                    this.setState({current: "rules"})
                }>规则更新</a>
                <a href="javascript:void(0);" className={this.state.current === "ip" ? "active" : ""} onClick={() =>
                    this.setState({current: "ip"})
                }>IP 控制</a>
                <a href="javascript:void(0);" className={this.state.current === "policy" ? "active" : ""} onClick={() =>
                    this.setState({current: "policy"})
                }>策略控制</a>
                <a href="javascript:void(0);" className={this.state.current === "log" ? "active" : ""} onClick={() =>
                    this.setState({current: "log"})
                }>实时日志</a>
                <a href="javascript:void(0);" className={this.state.current === "traffic" ? "active" : ""} onClick={() =>
                    this.setState({current: "traffic"})
                }>流量监控</a>
            </div>
            {this.state.current === "base" && <QuickSelect key={"quick-select"}/>}
            {this.state.current === "base" && <Status key={"status"}/>}
            <div className="tab-content">
                {content}
            </div>
            <Copyright key={"copyright"}/>
        </div>
    }
}

export default Main
