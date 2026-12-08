[CmdletBinding()]
param(
    [string]$Version = "1.1.16",
    [string]$OutputDirectory = "",
    [switch]$AutoStart
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
if ([string]::IsNullOrWhiteSpace($OutputDirectory)) {
    $OutputDirectory = Join-Path $root "dist"
}

$stageRoot = Join-Path $env:TEMP ("merlinbox-offline-" + [guid]::NewGuid().ToString("N"))
$moduleRoot = Join-Path $stageRoot "merlinbox"
$offlineRoot = Join-Path $root "packaging\offline\merlinbox"
$runtimeItems = @(
    "bin", "conf", "db", "res", "scripts", "sh", "wwwroot",
    "merlin-box.sh", "start_merlin_box.sh", "LICENSE", "README.md", "README.zh-CN.md"
)

try {
    New-Item -ItemType Directory -Force -Path $moduleRoot | Out-Null
    foreach ($item in $runtimeItems) {
        $source = Join-Path $root $item
        if (Test-Path -LiteralPath $source) {
            Copy-Item -LiteralPath $source -Destination $moduleRoot -Recurse -Force
        }
    }

    # Never put a local/live node list into a distributable package.
    $liveConfig = Join-Path $moduleRoot "conf\config.json"
    if (Test-Path -LiteralPath $liveConfig) {
        Remove-Item -LiteralPath $liveConfig -Force
    }
    $example = Join-Path $moduleRoot "conf\config.json.example"
    if (!(Test-Path -LiteralPath $example)) {
        throw "conf/config.json.example is missing"
    }

    Copy-Item -LiteralPath (Join-Path $offlineRoot ".valid") -Destination $moduleRoot -Force
    Copy-Item -LiteralPath (Join-Path $offlineRoot "version") -Destination $moduleRoot -Force
    Copy-Item -LiteralPath (Join-Path $offlineRoot "install.sh") -Destination $moduleRoot -Force
    Copy-Item -LiteralPath (Join-Path $offlineRoot "uninstall.sh") -Destination $moduleRoot -Force
    Copy-Item -LiteralPath (Join-Path $offlineRoot "webs") -Destination $moduleRoot -Recurse -Force
    if ($AutoStart) {
        # Deployment-only marker: the canonical offline package remains
        # install-without-start, while an explicitly requested deployment
        # package can start the already-installed configuration.
        Set-Content -LiteralPath (Join-Path $moduleRoot "start-on-install") -Value "1" -NoNewline -Encoding ascii
    }

    $versionPath = Join-Path $moduleRoot "version"
    Set-Content -LiteralPath $versionPath -Value $Version -NoNewline -Encoding ascii
    (Get-Content -LiteralPath (Join-Path $moduleRoot "install.sh") -Raw) -replace 'VERSION="[0-9.]+"', ('VERSION="' + $Version + '"') |
        Set-Content -LiteralPath (Join-Path $moduleRoot "install.sh") -NoNewline -Encoding utf8
    $aspPath = Join-Path $moduleRoot "webs\Module_merlinbox.asp"
    (Get-Content -LiteralPath $aspPath -Raw) -replace '(?<=当前版本：<code>)[0-9.]+(?=</code>)', $Version |
        Set-Content -LiteralPath $aspPath -NoNewline -Encoding utf8

    New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
    $archive = Join-Path $OutputDirectory ("merlinbox_mtk_full_{0}.tar.gz" -f $Version)

    # Windows file systems do not expose Unix executable bits, so bsdtar
    # would store install.sh as 0644.  The software center executes that
    # script directly and rejects a non-executable entry as "Exec format
    # error".  Write the archive with the intended POSIX modes explicitly.
    $archiveStream = [System.IO.File]::Create($archive)
    $gzipStream = [System.IO.Compression.GZipStream]::new(
        $archiveStream,
        [System.IO.Compression.CompressionLevel]::Optimal,
        $false
    )
    $tarWriter = [System.Formats.Tar.TarWriter]::new($gzipStream, $false)
    try {
        $modeRead = [System.IO.UnixFileMode]::UserRead -bor
            [System.IO.UnixFileMode]::GroupRead -bor
            [System.IO.UnixFileMode]::OtherRead
        $modeWrite = [System.IO.UnixFileMode]::UserWrite
        $modeExecute = [System.IO.UnixFileMode]::UserExecute -bor
            [System.IO.UnixFileMode]::GroupExecute -bor
            [System.IO.UnixFileMode]::OtherExecute

        $entries = @(
            Get-Item -LiteralPath $moduleRoot
            Get-ChildItem -LiteralPath $moduleRoot -Recurse -Force
        ) | Sort-Object { $_.FullName.Length }, FullName

        foreach ($item in $entries) {
            $relative = [System.IO.Path]::GetRelativePath($stageRoot, $item.FullName).Replace('\', '/')
            if ($item.PSIsContainer) {
                $entry = [System.Formats.Tar.PaxTarEntry]::new(
                    [System.Formats.Tar.TarEntryType]::Directory,
                    $relative
                )
                $entry.Mode = $modeRead -bor $modeWrite -bor $modeExecute
                $tarWriter.WriteEntry($entry)
                continue
            }

            $entry = [System.Formats.Tar.PaxTarEntry]::new(
                [System.Formats.Tar.TarEntryType]::RegularFile,
                $relative
            )
            $entry.Mode = $modeRead -bor $modeWrite
            if ($relative -match '/(install|uninstall|merlin-box|start_merlin_box)\.sh$' -or
                $relative -match '/(bin|scripts|sh)/[^/]+$') {
                $entry.Mode = $entry.Mode -bor $modeExecute
            }
            $entry.ModificationTime = [DateTimeOffset]$item.LastWriteTimeUtc
            $entry.DataStream = [System.IO.File]::OpenRead($item.FullName)
            try {
                $tarWriter.WriteEntry($entry)
            }
            finally {
                $entry.DataStream.Dispose()
            }
        }
    }
    finally {
        $tarWriter.Dispose()
        $gzipStream.Dispose()
        $archiveStream.Dispose()
    }

    Get-FileHash -LiteralPath $archive -Algorithm SHA256
    Get-Item -LiteralPath $archive | Select-Object FullName, Length
}
finally {
    if (Test-Path -LiteralPath $stageRoot) {
        Remove-Item -LiteralPath $stageRoot -Recurse -Force
    }
}
