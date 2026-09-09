<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>merlin-box MTK</title>
    <script type="text/javascript">
        // Software Center reads these metadata variables; keeping them in a
        // script prevents the values from being rendered as page text.
        var PKG_NAME="merlinbox"
        var PKG_ARCH="mtk"
        var PKG_TYPE="full"
        var PKG_EXTA=""
    </script>
    <style>
        :root { color-scheme: light; }
        html, body { width: 100%; height: 100%; }
        body { margin: 0; overflow: hidden; background: #101722; }
        iframe { display: block; width: 100%; height: 100%; border: 0; background: #101722; }
        .fallback { padding: 24px; color: #333; }
    </style>
</head>
<body onload="initial();">
    <iframe id="merlinbox-ui" title="merlin-box 管理页面" allow="clipboard-read; clipboard-write"></iframe>
    <noscript><div class="fallback">请启用浏览器 JavaScript 后重新打开软件中心页面。</div></noscript>
    <script>
        function initial() {
            var host = window.location.hostname || "192.168.50.1";
            var uiUrl = "http://" + host + ":17808/?embedded=1";
            document.getElementById("merlinbox-ui").src = uiUrl;
        }
    </script>
</body>
</html>
