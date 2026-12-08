package handlers

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"merlin-box-ui/global"
	httpHelper "merlin-box-ui/helper/http"
	"merlin-box-ui/model/resp"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

const (
	ruleFetchTimeout     = 30 * time.Second
	ruleMaxBytes         = 8 * 1024 * 1024
	ruleFetchConcurrency = 2
)

// ruleSource 是服务端固定维护的来源清单。地址不从请求中读取，避免把
// 更新接口变成任意 URL 下载器；新增来源需要在这里经过代码审查后再发布。
type ruleSource struct {
	Key    string
	Group  string
	Label  string
	URL    string
	Target string
	Kind   string
}

var ruleSources = []ruleSource{
	{
		Key:    "chn-ip4",
		Group:  "rules",
		Label:  "中国 IPv4 网段",
		URL:    "https://raw.githubusercontent.com/LandDuck/merlin-box/main/res/chn-ip4.txt",
		Target: "res/chn-ip4.txt",
		Kind:   "ipv4",
	},
	{
		Key:    "chn-ip6",
		Group:  "rules",
		Label:  "中国 IPv6 网段",
		URL:    "https://raw.githubusercontent.com/LandDuck/merlin-box/main/res/chn-ip6.txt",
		Target: "res/chn-ip6.txt",
		Kind:   "ipv6",
	},
	{
		Key:    "gfw-site",
		Group:  "rules",
		Label:  "GFW 域名列表",
		URL:    "https://raw.githubusercontent.com/pexcn/daily/gh-pages/gfwlist/gfwlist.txt",
		Target: "res/gfw-site.txt",
		Kind:   "domain",
	},
}

var ruleUpdateMu sync.Mutex

var domainLabelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// CheckRuleSources 检查固定规则来源是否能从路由器本身访问，并验证内容形态。
// 这是运行时检查，结果比开发机上的网络测试更能代表用户路由器的实际可用性。
func CheckRuleSources(w http.ResponseWriter, r *http.Request) {
	ruleUpdateMu.Lock()
	defer ruleUpdateMu.Unlock()
	if !tryAcquireHeavyTask() {
		httpHelper.ResponseFailure(w, "规则/订阅任务正在执行，请稍后重试")
		return
	}
	defer releaseHeavyTask()

	// 这里只检查来源，不需要把每个响应正文继续保留到返回阶段。
	// 丢弃正文可避免多个大规则文件同时驻留在路由器内存中。
	results := fetchSources(ruleSources, false)
	statuses := make([]resp.RuleSourceStatus, 0, len(results)+1)
	for _, result := range results {
		statuses = append(statuses, result.status)
	}
	statuses = append(statuses, ssidDomesticSnapshotStatus())
	httpHelper.ResponseSuccess(w, resp.RuleSourcesResponse{
		GeneratedAt: time.Now().UnixMilli(),
		Sources:     statuses,
		Note:        "远程来源由路由器检查；SS-ID 国内域名为随包快照，不由 LandDuck 更新覆盖。来源可用不代表代理当前已重启。",
	})
}

// UpdateRules 更新中国 IPv4/IPv6 与 GFW 域名规则。SS-ID 国内域名是随包快照，不被此更新覆盖。
func UpdateRules(w http.ResponseWriter, r *http.Request) {
	updateRuleGroup(w, "rules")
}

// UpdateRuleLists 保留旧 API 路径以便旧版前端获得明确提示；fancyss
// 上游规则已经停用，不再下载或应用这些域名白名单/黑名单。
func UpdateRuleLists(w http.ResponseWriter, r *http.Request) {
	httpHelper.ResponseFailure(w, "fancyss 兼容域名白名单和黑名单已停用，请刷新页面使用 merlin-box 规则")
}

func updateRuleGroup(w http.ResponseWriter, group string) {
	ruleUpdateMu.Lock()
	defer ruleUpdateMu.Unlock()
	if !tryAcquireHeavyTask() {
		httpHelper.ResponseFailure(w, "规则/订阅任务正在执行，请稍后重试")
		return
	}
	defer releaseHeavyTask()

	sources := sourcesForGroup(group)
	if len(sources) == 0 {
		httpHelper.ResponseFailure(w, "未知的规则分组")
		return
	}

	results := fetchSources(sources, true)
	statuses := make([]resp.RuleSourceStatus, 0, len(results)+1)
	staging := make(map[string]string, len(sources))
	defer func() {
		for _, path := range staging {
			_ = os.Remove(path)
		}
	}()
	for _, result := range results {
		source := result.source
		statuses = append(statuses, result.status)
		if !result.status.Available {
			httpHelper.ResponseFailure(w, fmt.Sprintf("%s 更新失败：%s", source.Label, result.status.Message))
			return
		}
		staging[source.Key] = result.contentPath
	}
	statuses = append(statuses, ssidDomesticSnapshotStatus())

	updated := make([]string, 0, len(sources))
	for _, source := range sources {
		if err := writeRuleFileFromPath(source.Target, staging[source.Key]); err != nil {
			httpHelper.ResponseFailure(w, fmt.Sprintf("写入 %s 失败：%v", source.Target, err))
			return
		}
		updated = append(updated, source.Target)
	}

	configApplied := false
	warning := ""
	if _, err := rebuildRuntimeConfig(); err != nil {
		warning = "规则文件已更新，但生成 sing-box 配置失败：" + err.Error()
	} else {
		configApplied = true
	}

	httpHelper.ResponseSuccess(w, resp.RuleUpdateResponse{
		Group:           group,
		UpdatedFiles:    updated,
		Sources:         statuses,
		ConfigApplied:   configApplied,
		RestartRequired: true,
		Warning:         warning,
		Note:            "已写入并重建配置；为避免意外改变网络连接，本次不会启动或重启代理。",
	})
}

// ssidDomesticSnapshotStatus reports the bundled SS-ID domain snapshot without
// fetching the archive on every rule check. Keeping it outside ruleSources also
// ensures the LandDuck updater can never overwrite the imported SS-ID data.
func ssidDomesticSnapshotStatus() resp.RuleSourceStatus {
	status := resp.RuleSourceStatus{
		Key:       "ssid-cn-domain",
		Group:     "rules",
		Label:     "SS-ID 国内域名快照",
		URL:       "https://dl.gameddns.com/download/ssid-merlin-arm64.tar.gz",
		Target:    "res/chn-site.txt",
		Method:    "bundle",
		CheckedAt: time.Now().UnixMilli(),
	}
	file, err := os.Open(filepath.Join(global.ResDir, "chn-site.txt"))
	if err != nil {
		status.Message = "未找到随包导入的 SS-ID 域名文件：" + err.Error()
		return status
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		status.Message = err.Error()
		return status
	}
	status.Bytes = info.Size()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			status.Lines++
		}
	}
	if err := scanner.Err(); err != nil {
		status.Message = err.Error()
		return status
	}
	status.Available = status.Lines > 0
	if status.Available {
		status.Message = "已随包导入；规则更新按钮不会用 LandDuck 内容覆盖此快照"
	} else {
		status.Message = "随包 SS-ID 域名文件为空"
	}
	return status
}

func sourcesForGroup(group string) []ruleSource {
	result := make([]ruleSource, 0, len(ruleSources))
	for _, source := range ruleSources {
		if source.Group == group {
			result = append(result, source)
		}
	}
	return result
}

func statusForSource(source ruleSource) resp.RuleSourceStatus {
	path, status := fetchAndValidate(source)
	if path != "" {
		_ = os.Remove(path)
	}
	return status
}

type sourceFetchResult struct {
	source      ruleSource
	contentPath string
	status      resp.RuleSourceStatus
}

// fetchSources 并发检查来源，避免其中一个不可达的地址阻塞整个页面。
// 同时限制网络响应并发数，避免 512 MiB 路由器在多个来源各自保留
// response body 时出现不必要的瞬时内存峰值。只有更新流程需要正文；
// 纯检查流程会在校验后立即释放正文。返回顺序仍与传入清单一致。
func fetchSources(sources []ruleSource, retainContent bool) []sourceFetchResult {
	results := make([]sourceFetchResult, len(sources))
	slots := make(chan struct{}, ruleFetchConcurrency)
	var wait sync.WaitGroup
	wait.Add(len(sources))
	for index, source := range sources {
		go func(index int, source ruleSource) {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			contentPath, status := fetchAndValidate(source)
			if !retainContent {
				_ = os.Remove(contentPath)
				contentPath = ""
			}
			results[index] = sourceFetchResult{source: source, contentPath: contentPath, status: status}
		}(index, source)
	}
	wait.Wait()
	return results
}

func fetchAndValidate(source ruleSource) (string, resp.RuleSourceStatus) {
	status := resp.RuleSourceStatus{
		Key:       source.Key,
		Group:     source.Group,
		Label:     source.Label,
		URL:       source.URL,
		Target:    source.Target,
		CheckedAt: time.Now().UnixMilli(),
		Method:    "未连接",
	}

	contentPath, method, err := fetchRuleSource(source.URL)
	status.Method = method
	if err != nil {
		status.Message = err.Error()
		return "", status
	}
	info, statErr := os.Stat(contentPath)
	if statErr != nil {
		status.Message = statErr.Error()
		_ = os.Remove(contentPath)
		return "", status
	}
	status.Bytes = info.Size()
	lines, err := validateRuleFile(source.Kind, contentPath)
	status.Lines = lines
	if err != nil {
		status.Message = err.Error()
		_ = os.Remove(contentPath)
		return "", status
	}
	status.Available = true
	status.Message = "来源可用，内容校验通过"
	return contentPath, status
}

// fetchRuleSource 先尝试路由器直连；失败后通过 merlin-box 的本地 SOCKS5
// 端口重试。两种方式都失败时返回合并后的简短原因，便于页面排查。
func fetchRuleSource(rawURL string) (string, string, error) {
	directContent, directErr := fetchWithClient(rawURL, false)
	if directErr == nil {
		return directContent, "direct", nil
	}

	proxyContent, proxyErr := fetchWithClient(rawURL, true)
	if proxyErr == nil {
		return proxyContent, "socks5", nil
	}
	return "", "direct+socks5", fmt.Errorf("直连：%s；SOCKS5：%s", compactError(directErr), compactError(proxyErr))
}

func fetchWithClient(rawURL string, useProxy bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ruleFetchTimeout)
	defer cancel()

	transport := &http.Transport{
		Proxy:                 nil,
		TLSHandshakeTimeout:   12 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
		MaxIdleConnsPerHost:   1,
		MaxConnsPerHost:       2,
	}
	if useProxy {
		dialer, err := proxy.SOCKS5("tcp", "127.0.0.1:"+strconv.Itoa(global.SocksPort), nil, &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second})
		if err != nil {
			return "", err
		}
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			safeAddress, err := publicRuleDialTarget(ctx, address)
			if err != nil {
				return nil, err
			}
			return proxyDialContext(ctx, dialer, network, safeAddress)
		}
	} else {
		transport.DialContext = publicRuleDialAddressForNetwork
	}
	client := &http.Client{Transport: transport, Timeout: ruleFetchTimeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("规则来源重定向次数超过限制")
		}
		return validateRuleRedirect(req.URL)
	}}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "merlinbox/1.1.6 rule updater")
	request.Header.Set("Accept", "text/plain,*/*;q=0.8")
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("HTTP %s", response.Status)
	}
	if response.ContentLength > ruleMaxBytes {
		return "", fmt.Errorf("内容超过 %d MiB 限制", ruleMaxBytes/(1024*1024))
	}
	if err := os.MkdirAll(global.ResDir, 0o755); err != nil {
		return "", err
	}
	temporary, err := os.CreateTemp(global.ResDir, ".merlinbox-rule-source-*")
	if err != nil {
		return "", err
	}
	temporaryName := temporary.Name()
	keep := false
	defer func() {
		_ = temporary.Close()
		if !keep {
			_ = os.Remove(temporaryName)
		}
	}()
	if err := temporary.Chmod(0o600); err != nil {
		return "", err
	}
	count, err := io.Copy(temporary, io.LimitReader(response.Body, ruleMaxBytes+1))
	if err != nil {
		return "", err
	}
	if count > ruleMaxBytes {
		return "", fmt.Errorf("内容超过 %d MiB 限制", ruleMaxBytes/(1024*1024))
	}
	if err := temporary.Sync(); err != nil {
		return "", err
	}
	if err := temporary.Close(); err != nil {
		return "", err
	}
	keep = true
	return temporaryName, nil
}

func proxyDialContext(ctx context.Context, dialer proxy.Dialer, network, address string) (net.Conn, error) {
	if contextDialer, ok := dialer.(proxy.ContextDialer); ok {
		return contextDialer.DialContext(ctx, network, address)
	}
	resultCh := make(chan struct {
		conn net.Conn
		err  error
	}, 1)
	go func() {
		conn, err := dialer.Dial(network, address)
		resultCh <- struct {
			conn net.Conn
			err  error
		}{conn: conn, err: err}
	}()
	select {
	case result := <-resultCh:
		return result.conn, result.err
	case <-ctx.Done():
		go func() {
			result := <-resultCh
			if result.conn != nil {
				_ = result.conn.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

func blockedRuleIP(ip net.IP) bool {
	return ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

func publicRuleDialAddress(ctx context.Context, address string) (net.Conn, error) {
	safeAddress, err := publicRuleDialTarget(ctx, address)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	return dialer.DialContext(ctx, "tcp", safeAddress)
}

func publicRuleDialAddressForNetwork(ctx context.Context, network, address string) (net.Conn, error) {
	safeAddress, err := publicRuleDialTarget(ctx, address)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	return dialer.DialContext(ctx, network, safeAddress)
}

func publicRuleDialTarget(ctx context.Context, address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", err
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		if blockedRuleIP(ip) {
			return "", fmt.Errorf("规则来源目标属于本机或内网")
		}
		return net.JoinHostPort(ip.String(), port), nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(lookupCtx, "ip", host)
	if err != nil {
		return "", err
	}
	for _, ip := range ips {
		if !blockedRuleIP(ip) {
			return net.JoinHostPort(ip.String(), port), nil
		}
	}
	return "", fmt.Errorf("规则来源未解析到公网 IP")
}

func validateRuleRedirect(rawURL *url.URL) error {
	if rawURL == nil || (rawURL.Scheme != "http" && rawURL.Scheme != "https") || rawURL.Hostname() == "" || rawURL.User != nil {
		return fmt.Errorf("规则来源重定向目标不合法")
	}
	_, err := publicRuleDialTarget(context.Background(), net.JoinHostPort(rawURL.Hostname(), func() string {
		if rawURL.Port() != "" {
			return rawURL.Port()
		}
		if rawURL.Scheme == "https" {
			return "443"
		}
		return "80"
	}()))
	return err
}

func validateRuleContent(kind string, content []byte) (int, error) {
	if len(bytes.TrimSpace(content)) == 0 {
		return 0, fmt.Errorf("返回内容为空")
	}
	preview := strings.ToLower(string(content[:minInt(len(content), 512)]))
	if strings.Contains(preview, "<html") || strings.Contains(preview, "<!doctype") || strings.Contains(preview, "access denied") {
		return 0, fmt.Errorf("返回内容疑似错误页，不写入规则文件")
	}

	validLines := 0
	scanner := bufio.NewScanner(bytes.NewReader(content))
	// 规则源每行通常只有几十字节；限制单行长度可以避免异常来源
	// 在校验阶段申请不可控的大字符串，同时保留 64 KiB 的兼容余量。
	scanner.Buffer(make([]byte, 1024), 64*1024)
	for scanner.Scan() {
		rawLine := scanner.Text()
		line := strings.TrimSpace(strings.SplitN(rawLine, "#", 2)[0])
		if line == "" {
			continue
		}
		var valid bool
		switch kind {
		case "ipv4":
			valid = validIPRule(line, false)
		case "ipv6":
			valid = validIPRule(line, true)
		case "domain":
			valid = validDomainRule(line, false)
		case "domain-keyword":
			valid = validDomainRule(line, true)
		default:
			return 0, fmt.Errorf("未知规则类型")
		}
		if !valid {
			return validLines, fmt.Errorf("第 %d 行格式不合法", validLines+1)
		}
		validLines++
	}
	if err := scanner.Err(); err != nil {
		return validLines, fmt.Errorf("读取规则内容失败（单行可能超过 64 KiB）: %w", err)
	}
	if validLines == 0 {
		return 0, fmt.Errorf("没有找到可用规则行")
	}
	return validLines, nil
}

// validateRuleFile validates a staged response without materializing the
// complete rule set in the Go heap.  The in-memory helper above remains for
// small unit fixtures and backwards-compatible callers.
func validateRuleFile(kind, path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if info.Size() == 0 {
		return 0, fmt.Errorf("返回内容为空")
	}
	preview := make([]byte, 512)
	n, _ := file.Read(preview)
	previewText := strings.ToLower(string(preview[:n]))
	if strings.Contains(previewText, "<html") || strings.Contains(previewText, "<!doctype") || strings.Contains(previewText, "access denied") {
		return 0, fmt.Errorf("返回内容疑似错误页，不写入规则文件")
	}
	if _, err := file.Seek(0, 0); err != nil {
		return 0, err
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024), 64*1024)
	validLines := 0
	for scanner.Scan() {
		rawLine := scanner.Text()
		line := strings.TrimSpace(strings.SplitN(rawLine, "#", 2)[0])
		if line == "" {
			continue
		}
		var valid bool
		switch kind {
		case "ipv4":
			valid = validIPRule(line, false)
		case "ipv6":
			valid = validIPRule(line, true)
		case "domain":
			valid = validDomainRule(line, false)
		case "domain-keyword":
			valid = validDomainRule(line, true)
		default:
			return 0, fmt.Errorf("未知规则类型")
		}
		if !valid {
			return validLines, fmt.Errorf("第 %d 行格式不合法", validLines+1)
		}
		validLines++
	}
	if err := scanner.Err(); err != nil {
		return validLines, fmt.Errorf("读取规则内容失败（单行可能超过 64 KiB）: %w", err)
	}
	if validLines == 0 {
		return 0, fmt.Errorf("没有找到可用规则行")
	}
	return validLines, nil
}

func validIPRule(line string, wantIPv6 bool) bool {
	ip := net.ParseIP(line)
	if ip != nil {
		return (ip.To4() == nil) == wantIPv6
	}
	parsedIP, _, err := net.ParseCIDR(line)
	if err != nil || parsedIP == nil {
		return false
	}
	return (parsedIP.To4() == nil) == wantIPv6
}

func validDomainRule(line string, allowKeyword bool) bool {
	line = strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(line)), "*."), ".")
	minimumLength := 3
	if allowKeyword {
		// SmartDNS 关键词集合也可能包含一字母/两字母关键词（例如 cn）。
		minimumLength = 1
	}
	if len(line) < minimumLength || len(line) > 253 || strings.ContainsAny(line, " /\\:\t\r\n") {
		return false
	}
	labels := strings.Split(line, ".")
	if len(labels) < 2 && !allowKeyword {
		return false
	}
	for _, label := range labels {
		if len(label) > 63 || !domainLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func writeRuleFile(target string, content []byte) error {
	if err := os.MkdirAll(global.ResDir, 0o755); err != nil {
		return err
	}
	cleanTarget := filepath.Clean(target)
	if filepath.IsAbs(cleanTarget) || filepath.Dir(cleanTarget) != "res" || filepath.Base(cleanTarget) == "." {
		return fmt.Errorf("拒绝写入非法目标路径")
	}
	destination := filepath.Join(global.ResDir, filepath.Base(cleanTarget))
	normalized := bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
	if len(normalized) == 0 || normalized[len(normalized)-1] != '\n' {
		normalized = append(normalized, '\n')
	}
	temporary, err := os.CreateTemp(global.ResDir, ".merlinbox-rule-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0o644); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(normalized); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryName, destination); err != nil {
		// Windows development builds cannot replace an existing file atomically;
		// the router's Linux rename path remains atomic and retains the old file
		// when the replacement fails.
		if runtime.GOOS != "windows" {
			return err
		}
		if removeErr := os.Remove(destination); removeErr != nil && !os.IsNotExist(removeErr) {
			return err
		}
		if renameErr := os.Rename(temporaryName, destination); renameErr != nil {
			return renameErr
		}
	}
	return nil
}

func writeRuleFileFromPath(target, sourcePath string) error {
	if err := os.MkdirAll(global.ResDir, 0o755); err != nil {
		return err
	}
	cleanTarget := filepath.Clean(target)
	if filepath.IsAbs(cleanTarget) || filepath.Dir(cleanTarget) != "res" || filepath.Base(cleanTarget) == "." {
		return fmt.Errorf("拒绝写入非法目标路径")
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	destination := filepath.Join(global.ResDir, filepath.Base(cleanTarget))
	temporary, err := os.CreateTemp(global.ResDir, ".merlinbox-rule-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0o644); err != nil {
		_ = temporary.Close()
		return err
	}
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 1024), 64*1024)
	for scanner.Scan() {
		if _, err := temporary.Write(append(append([]byte(nil), scanner.Bytes()...), '\n')); err != nil {
			_ = temporary.Close()
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryName, destination); err != nil {
		if runtime.GOOS != "windows" {
			return err
		}
		if removeErr := os.Remove(destination); removeErr != nil && !os.IsNotExist(removeErr) {
			return err
		}
		if renameErr := os.Rename(temporaryName, destination); renameErr != nil {
			return renameErr
		}
	}
	return nil
}

func compactError(err error) string {
	if err == nil {
		return "未知错误"
	}
	message := strings.TrimSpace(err.Error())
	if len(message) > 180 {
		return message[:180] + "…"
	}
	return message
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
