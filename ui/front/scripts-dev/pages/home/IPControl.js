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

const IPv4RegExp = /^(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:\.(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3})$/;

function isValidIPv4(ipAddress) {
    return IPv4RegExp.test(ipAddress);
}

function isValidIPv6(ipAddress) {
    const normalized = ipAddress.trim();
    if (normalized === "" || normalized === "::") {
        return true;
    }
    if (normalized.includes("%")) {
        return false;
    }
    if (/:{3,}/.test(normalized)) {
        return false;
    }
    if (normalized.includes(".")) {
        const lastColonIndex = normalized.lastIndexOf(":");
        if (lastColonIndex < 0) {
            return false;
        }
        const left = normalized.substring(0, lastColonIndex);
        const right = normalized.substring(lastColonIndex + 1);
        if (!isValidIPv4(right)) {
            return false;
        }
        const parts = left.split(":").filter(Boolean);
        if (parts.length === 0 || parts.length > 6) {
            return false;
        }
        return parts.every((part) => /^[0-9A-Fa-f]{1,4}$/.test(part));
    }

    if (normalized.includes("::")) {
        const parts = normalized.split("::");
        if (parts.length > 2) {
            return false;
        }
        const left = parts[0] ? parts[0].split(":").filter(Boolean) : [];
        const right = parts[1] ? parts[1].split(":").filter(Boolean) : [];
        if (left.length + right.length > 7) {
            return false;
        }
        return [...left, ...right].every((part) => /^[0-9A-Fa-f]{1,4}$/.test(part));
    }

    const parts = normalized.split(":");
    if (parts.length !== 8) {
        return false;
    }

    return parts.every((part) => /^[0-9A-Fa-f]{1,4}$/.test(part));
}

function isValidIPv4Wildcard(ipAddress) {
    if (ipAddress === "*") {
        return true;
    }
    const parts = ipAddress.split(".");
    if (parts.length === 0 || parts.length > 4) {
        return false;
    }
    let wildcardIndex = -1;
    for (let index = 0; index < parts.length; index += 1) {
        const part = parts[index];
        if (part === "*") {
            if (wildcardIndex < 0) {
                wildcardIndex = index;
            }
            continue;
        }
        if (wildcardIndex >= 0 || !/^\d{1,3}$/.test(part) || Number(part) > 255) {
            return false;
        }
    }
    return wildcardIndex >= 0 || parts.length === 4;
}

function isValidIPv6Groups(groups) {
    return groups.length > 0 && groups.length <= 7 && groups.every((part) => /^[0-9A-Fa-f]{1,4}$/.test(part));
}

function isValidIPv6Wildcard(ipAddress) {
    if (ipAddress === "*") {
        return true;
    }
    const firstWildcard = ipAddress.indexOf("*");
    if (firstWildcard < 0 || (firstWildcard > 0 && ipAddress[firstWildcard - 1] !== ":")) {
        return false;
    }
    const suffix = ipAddress.substring(firstWildcard + 1);
    if (suffix.replace(/[:*]/g, "") !== "") {
        return false;
    }

    let prefix = ipAddress.substring(0, firstWildcard);
    if (prefix.endsWith("::")) {
        const left = prefix.substring(0, prefix.length - 2);
        if (left === "") {
            return true;
        }
        return !left.includes("::") && isValidIPv6Groups(left.split(":"));
    }
    if (prefix.endsWith(":")) {
        prefix = prefix.substring(0, prefix.length - 1);
    }
    if (prefix === "") {
        return true;
    }
    if (prefix.includes("::")) {
        const pieces = prefix.split("::");
        if (pieces.length !== 2) {
            return false;
        }
        const left = pieces[0] ? pieces[0].split(":") : [];
        const right = pieces[1] ? pieces[1].split(":") : [];
        return left.length + right.length < 8 &&
            8 - left.length - right.length - 1 >= 1 &&
            (left.length === 0 || isValidIPv6Groups(left)) &&
            (right.length === 0 || isValidIPv6Groups(right));
    }
    return isValidIPv6Groups(prefix.split(":"));
}

function isValidCIDR(ipAddress, ipVersion) {
    const separator = ipAddress.indexOf("/");
    if (separator <= 0 || ipAddress.indexOf("/", separator + 1) >= 0) {
        return false;
    }
    const address = ipAddress.substring(0, separator);
    const prefix = ipAddress.substring(separator + 1);
    if (!/^\d+$/.test(prefix)) {
        return false;
    }
    const max = ipVersion === "ipv4" ? 32 : 128;
    const prefixLength = Number(prefix);
    return prefixLength >= 0 && prefixLength <= max &&
        (ipVersion === "ipv4" ? isValidIPv4(address) : isValidIPv6(address));
}

function isValidIPAddress(ipAddress, ipVersion) {
    const normalized = ipAddress.trim();
    if (normalized.includes("/")) {
        return isValidCIDR(normalized, ipVersion);
    }
    if (normalized.includes("*")) {
        return ipVersion === "ipv4" ? isValidIPv4Wildcard(normalized) : isValidIPv6Wildcard(normalized);
    }
    if (!ipAddress || ipAddress.trim() === "") {
        return false;
    }
    if (ipVersion === "ipv4") {
        return isValidIPv4(normalized);
    }
    return isValidIPv6(normalized);
}

/**
 * IPControl
 */
class IPControl extends React.Component {

    constructor(props) {
        super(props);
        this.state = {
            whitelistError: false,
            blacklistError: false,
            whitelist: "",
            blacklist: "",
            mode: "all"
        };
    }

    #check() {
        const checkIpList = (ipText, version) => {
            const lines = ipText.split(/\r?\n/);
            for (const line of lines) {
                const trimmedLine = line.trim();
                if (trimmedLine === "" || trimmedLine.startsWith("#")) {
                    continue;
                }
                const commentIndex = trimmedLine.indexOf("#");
                const ipAddress = (commentIndex >= 0 ? trimmedLine.substring(0, commentIndex) : trimmedLine).trim();
                if (ipAddress === "") {
                    continue;
                }
                if (!isValidIPAddress(ipAddress, version)) {
                    return false;
                }
            }
            return true;
        };

        this.state.whitelistError = !checkIpList(this.state.whitelist, this.props.version);
        this.state.blacklistError = !checkIpList(this.state.blacklist, this.props.version);
        this.setState({
            whitelistError: this.state.whitelistError,
            blacklistError: this.state.blacklistError
        });
        if (this.state.whitelistError || this.state.blacklistError) {
            return false;
        }
        return true;
    }

    #load() {
        this.$http.sendPost({
            url: this.props.getConfigApi,
            success: (data) => {
                this.setState({
                    whitelist: data.whitelist || "",
                    blacklist: data.blacklist || "",
                    mode: data.mode || ((data.whitelist || "") ? "whitelist" : ((data.blacklist || "") ? "blacklist" : "all"))
                });
            }
        });
    }

    #save() {
        if (!this.#check()) {
            this.$helper.error(`配置中存在无效的 ${this.props.title} 地址，请检查后再保存。`);
            return;
        }

        this.$http.sendPost({
            url: this.props.saveConfigApi,
            data: {
                whitelist: this.state.whitelist,
                blacklist: this.state.blacklist,
                mode: this.state.mode
            },
            success: () => {
                this.$helper.success("配置保存成功，重启服务生效。");
            }
        });
    }

    componentDidMount() {
        this.#load();
    }

    render() {
        const panelName = this.props.title;
        const version = this.props.version === "ipv4" ? "IPv4" : "IPv6";
        return <section className="device-control mb-item">
            <div className="section-title">
                <span className="device-icon"/>
                <h2>{panelName}</h2>
            </div>
            <div className="device-hint">
                <div>🚀 中国地址默认直连，其余地址默认代理；白名单用于额外直连，黑名单用于强制代理。</div>
                <div>📝 支持 IP、CIDR 和尾部 * 通配（如 192.168.*、2001:db8:*）；支持使用 # 注释和空行。</div>
                <div>⚠️ * 只匹配连续的地址尾部，不能写在前缀中间（如 192.*.1.*）。</div>
                <div>⚠️ 选择白名单模式会清空黑名单，选择黑名单模式会清空白名单；“默认分流”保留两类规则。</div>
            </div>
            <div className="device-mode-row">
                <label>{version} 代理模式</label>
                <select className="feature-input" value={this.state.mode} onChange={(e) => this.setState({mode: e.target.value})}>
                    <option value="all">默认分流（白名单直连 + 黑名单强制代理）</option>
                    <option value="whitelist">仅使用白名单直连</option>
                    <option value="blacklist">仅使用黑名单强制代理</option>
                </select>
            </div>
            <div className="device-config">
                <div className="device-group">
                    <label>
                        {version} 白名单 (IP 地址)
                    </label>
                    <textarea
                        className={`device-editor ${this.state.whitelistError ? "error" : ""}`}
                        placeholder={this.props.version === "ipv4" ? "192.168.1.10\n192.168.*\n10.0.0.0/8" : "2001:4860:4860::8888\n2001:db8:*\n::1"}
                        value={this.state.whitelist}
                        onChange={(e) => {
                            this.state.whitelist = e.target.value;
                            this.setState({
                                whitelist: this.state.whitelist
                            });
                            this.#check();
                        }}
                    />
                </div>
                <div className="device-group">
                    <label>
                        {version} 黑名单 (IP 地址)
                    </label>
                    <textarea
                        className={`device-editor ${this.state.blacklistError ? "error" : ""}`}
                        placeholder={this.props.version === "ipv4" ? "8.8.8.8\n8.8.*\n1.1.1.1" : "2001:4860:4860::8888\n2606:4700:*\n2606:4700:4700::1111"}
                        value={this.state.blacklist}
                        onChange={(e) => {
                            this.state.blacklist = e.target.value;
                            this.setState({
                                blacklist: this.state.blacklist
                            });
                            this.#check();
                        }}
                    />
                </div>
            </div>
            <div className="device-footer">
                <button className="save-button" onClick={() => {
                    this.#save();
                }}>
                    保存配置
                </button>
            </div>
        </section>
    }
}

export default IPControl
