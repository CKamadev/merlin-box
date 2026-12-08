# SS-ID rules import

The MTK offline package includes a snapshot of SS-ID's domestic routing data. It
does not replace or run the SS-ID proxy plugin.

- Source package: `https://dl.gameddns.com/download/ssid-merlin-arm64.tar.gz`
- Package version inspected: `1.0.6`
- `cn-domain.mrs` was converted with the official MetaCubeX `mihomo
  convert-ruleset domain mrs` command, then compiled with sing-box into a
  version-2 `.srs` binary rule-set containing 111,031 domain suffixes. The
  binary rule-set format avoids expanding the full list into the main config
  and uses sing-box's optimized domain-suffix matcher.
- `chnroute.txt` contains 3,897 IPv4 CIDRs; its embedded source comment dates
  the snapshot to 2026-09-25. The package contains no matching SS-ID IPv6 list,
  so merlin-box keeps its existing IPv6 source.

In rule and GFW modes, precedence is: domain block rules, user direct rules,
user forced-proxy rules, SS-ID domestic direct rules, then the LandDuck/PEXCN
GFW proxy list. Thus SS-ID data takes priority over the existing GFW source,
while explicit user rules (including Apple domains marked for proxy) remain in
control. SS-ID IPv4 CIDRs are added to the existing direct-routing ipset; an
overlap with LandDuck is harmless and ignored by ipset.

The SS-ID lists are bundled snapshots, not refreshed by the LandDuck rule
update button. A future snapshot refresh must repeat the official package
download, MRS conversion, sing-box rule-set compilation and validation, then
build a new offline package.
