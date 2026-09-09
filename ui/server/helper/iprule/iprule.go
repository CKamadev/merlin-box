/*
 * # merlin-box - IP rule parsing helpers.
 *
 * IP control entries are stored in the database in the form entered by the
 * user, but the router firewall and sing-box both consume canonical CIDRs.
 * This package keeps the two representations consistent and supports a
 * conservative trailing `*` wildcard (for example 192.168.* or
 * 2001:db8:*).
 */
package iprule

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Parse expands valid IP/CIDR/wildcard lines into canonical CIDR strings.
// Empty lines and comments are ignored. Invalid entries return an error so
// callers that accept user input can reject them rather than silently losing a
// rule.
func Parse(content string, ipv6 bool) ([]string, error) {
	seen := make(map[string]bool)
	result := make([]string, 0)
	var firstErr error
	for lineNumber, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(strings.SplitN(raw, "#", 2)[0])
		if line == "" {
			continue
		}
		entries, err := expand(line, ipv6)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("第 %d 行 %q 无效: %w", lineNumber+1, line, err)
			}
			continue
		}
		for _, entry := range entries {
			if !seen[entry] {
				seen[entry] = true
				result = append(result, entry)
			}
		}
	}
	return result, firstErr
}

// Normalize converts a user-entered list to one canonical CIDR per line.
// It is used for the files consumed by ipset; the database can still retain
// the original wildcard text for a friendly UI round trip.
func Normalize(content string, ipv6 bool) (string, error) {
	entries, err := Parse(content, ipv6)
	if err != nil {
		return "", err
	}
	return strings.Join(entries, "\n"), nil
}

func expand(value string, ipv6 bool) ([]string, error) {
	if strings.Contains(value, "*") {
		if ipv6 {
			return expandIPv6Wildcard(value)
		}
		return expandIPv4Wildcard(value)
	}

	entry, err := canonicalIPOrCIDR(value, ipv6)
	if err != nil {
		return nil, err
	}
	return []string{entry}, nil
}

func canonicalIPOrCIDR(value string, ipv6 bool) (string, error) {
	if _, network, err := net.ParseCIDR(value); err == nil {
		if !sameFamily(network.IP, ipv6) {
			return "", fmt.Errorf("地址族与当前列表不匹配")
		}
		return network.String(), nil
	}

	ip := net.ParseIP(value)
	if ip == nil || !sameFamily(ip, ipv6) {
		return "", fmt.Errorf("需要填写有效的 %s 地址、CIDR 或尾部 * 通配地址", familyName(ipv6))
	}
	bits := 128
	if ip.To4() != nil {
		bits = 32
		ip = ip.To4()
	}
	return (&net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}).String(), nil
}

func sameFamily(ip net.IP, ipv6 bool) bool {
	if ip == nil {
		return false
	}
	return (ip.To4() == nil) == ipv6
}

func familyName(ipv6 bool) string {
	if ipv6 {
		return "IPv6"
	}
	return "IPv4"
}

func expandIPv4Wildcard(value string) ([]string, error) {
	if strings.Contains(value, "/") {
		return nil, fmt.Errorf("通配地址不能与 CIDR 前缀同时使用")
	}
	if value == "*" {
		return []string{"0.0.0.0/0"}, nil
	}

	parts := strings.Split(value, ".")
	if len(parts) > 4 || len(parts) == 0 {
		return nil, fmt.Errorf("IPv4 通配格式应类似 192.168.*")
	}
	wildcard := -1
	octets := make([]int, 4)
	for index, part := range parts {
		part = strings.TrimSpace(part)
		if part == "*" {
			if wildcard < 0 {
				wildcard = index
			}
			continue
		}
		if wildcard >= 0 {
			return nil, fmt.Errorf("* 必须匹配地址的连续尾部")
		}
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 || value > 255 {
			return nil, fmt.Errorf("IPv4 八位组无效")
		}
		octets[index] = value
	}
	if wildcard < 0 && len(parts) != 4 {
		return nil, fmt.Errorf("完整 IPv4 地址需要 4 个八位组")
	}
	if wildcard < 0 {
		wildcard = 4
	}
	for index := wildcard; index < 4; index++ {
		octets[index] = 0
	}
	bits := wildcard * 8
	ip := net.IPv4(byte(octets[0]), byte(octets[1]), byte(octets[2]), byte(octets[3]))
	_, network, err := net.ParseCIDR(fmt.Sprintf("%s/%d", ip.String(), bits))
	if err != nil {
		return nil, err
	}
	return []string{network.String()}, nil
}

func expandIPv6Wildcard(value string) ([]string, error) {
	if strings.Contains(value, "/") {
		return nil, fmt.Errorf("通配地址不能与 CIDR 前缀同时使用")
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "*" {
		return []string{"::/0"}, nil
	}
	first := strings.IndexByte(value, '*')
	if first < 0 || (first > 0 && value[first-1] != ':') {
		return nil, fmt.Errorf("* 必须是独立的 IPv6 分组")
	}
	suffix := value[first+1:]
	if strings.Trim(suffix, ":*") != "" {
		return nil, fmt.Errorf("* 必须匹配地址的连续尾部")
	}

	prefix := value[:first]
	// `2001:db8::*` is the common shorthand for the /32 prefix; the
	// compressed zeros are part of the wildcard suffix rather than fixed
	// address groups.
	if strings.HasSuffix(prefix, "::") {
		left := strings.TrimSuffix(prefix, "::")
		groups, err := parseHexGroups(left)
		if err != nil {
			return nil, err
		}
		return []string{ipv6CIDR(groups, len(groups)*16)}, nil
	}

	prefix = strings.TrimSuffix(prefix, ":")
	if prefix == "" {
		return []string{"::/0"}, nil
	}
	if strings.Contains(prefix, "::") {
		parts := strings.Split(prefix, "::")
		if len(parts) != 2 {
			return nil, fmt.Errorf("IPv6 压缩格式无效")
		}
		left, err := parseHexGroups(parts[0])
		if err != nil {
			return nil, err
		}
		right, err := parseHexGroups(parts[1])
		if err != nil {
			return nil, err
		}
		// Treat the first * as the next hextet so :: expands to the fixed
		// zero groups needed to form an eight-hextet address.
		zeros := 8 - len(left) - len(right) - 1
		if zeros < 1 {
			return nil, fmt.Errorf("IPv6 通配前缀过长")
		}
		zeroGroups := make([]string, zeros)
		for index := range zeroGroups {
			zeroGroups[index] = "0"
		}
		groups := append(append(append([]string{}, left...), zeroGroups...), right...)
		return []string{ipv6CIDR(groups, len(groups)*16)}, nil
	}

	groups, err := parseHexGroups(prefix)
	if err != nil {
		return nil, err
	}
	if len(groups) > 7 {
		return nil, fmt.Errorf("IPv6 通配前缀最多包含 7 个 hextet")
	}
	return []string{ipv6CIDR(groups, len(groups)*16)}, nil
}

func parseHexGroups(value string) ([]string, error) {
	if value == "" {
		return nil, nil
	}
	parts := strings.Split(value, ":")
	groups := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("IPv6 hextet 不能为空")
		}
		if len(part) > 4 {
			return nil, fmt.Errorf("IPv6 hextet 过长")
		}
		if _, err := strconv.ParseUint(part, 16, 16); err != nil {
			return nil, fmt.Errorf("IPv6 hextet 无效")
		}
		groups = append(groups, part)
	}
	return groups, nil
}

func ipv6CIDR(prefix []string, bits int) string {
	groups := append([]string{}, prefix...)
	for len(groups) < 8 {
		groups = append(groups, "0")
	}
	ip := net.ParseIP(strings.Join(groups, ":"))
	if ip == nil {
		return "::/0"
	}
	network := &net.IPNet{IP: ip.Mask(net.CIDRMask(bits, 128)), Mask: net.CIDRMask(bits, 128)}
	return network.String()
}
