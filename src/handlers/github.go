package handlers

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"egithubapi/config"
	"egithubapi/utils"
)

var (
	// GitHub URL匹配正则表达式
	githubExps = []*regexp.Regexp{
		regexp.MustCompile(`^(?:https?://)?github\.com/([^/]+)/([^/]+)/(?:releases|archive)/.*`),
		regexp.MustCompile(`^(?:https?://)?github\.com/([^/]+)/([^/]+)/(?:blob|raw)/.*`),
		regexp.MustCompile(`^(?:https?://)?github\.com/([^/]+)/([^/]+)/(?:info|git-).*`),
		regexp.MustCompile(`^(?:https?://)?raw\.github(?:usercontent|)\.com/([^/]+)/([^/]+)/.+?/.+`),
		regexp.MustCompile(`^(?:https?://)?gist\.(?:githubusercontent|github)\.com/([^/]+)/([^/]+).*`),
		regexp.MustCompile(`^(?:https?://)?api\.github\.com/repos/([^/]+)/([^/]+)/.*`),
		regexp.MustCompile(`^(?:https?://)?huggingface\.co(?:/spaces)?/([^/]+)/(.+)`),
		regexp.MustCompile(`^(?:https?://)?cdn-lfs\.hf\.co(?:/spaces)?/([^/]+)/([^/]+)(?:/(.*))?`),
		regexp.MustCompile(`^(?:https?://)?(github|opengraph)\.githubassets\.com/([^/]+)/.+?`),
	}
)

// 全局变量：被阻止的内容类型
var blockedContentTypes = map[string]bool{
	"text/html":             true,
	"application/xhtml+xml": true,
	"text/xml":              true,
	"application/xml":       true,
}

// GitHubProxyHandler GitHub代理处理器
func GitHubProxyHandler(c *gin.Context) {
	rawPath := strings.TrimPrefix(c.Request.URL.RequestURI(), "/")

	for strings.HasPrefix(rawPath, "/") {
		rawPath = strings.TrimPrefix(rawPath, "/")
	}

	// 自动补全协议头
	//
	// 必须按「最长前缀优先」匹配：旧实现先判断 "http:/" 再判断 "http://"，
	// 于是 http://github.com/u/r 会先被删掉 "http:/" 剩下 "/github.com/...",
	// 再拼上 "https://" 得到 "https:///github.com/..."（三斜杠），
	// 正则不匹配，用户直接收到「无效输入」。
	switch {
	case strings.HasPrefix(rawPath, "https://"):
		// 已是目标协议，原样使用
	case strings.HasPrefix(rawPath, "http://"):
		// 统一升级为 https，避免明文回源
		rawPath = "https://" + strings.TrimPrefix(rawPath, "http://")
	case strings.HasPrefix(rawPath, "https:/"):
		// 客户端把 http(s)://… 的斜杠折叠成了一个
		rawPath = "https://" + strings.TrimPrefix(rawPath, "https:/")
	case strings.HasPrefix(rawPath, "http:/"):
		rawPath = "https://" + strings.TrimPrefix(rawPath, "http:/")
	default:
		rawPath = "https://" + rawPath
	}
	// 折叠可能出现的多余斜杠（如 https:///github.com）
	rawPath = strings.Replace(rawPath, ":///", "://", 1)

	matches := CheckGitHubURL(rawPath)
	if matches != nil {
		if allowed, reason := utils.GlobalAccessController.CheckGitHubAccess(matches); !allowed {
			var repoPath string
			if len(matches) >= 2 {
				username := matches[0]
				repoName := strings.TrimSuffix(matches[1], ".git")
				repoPath = username + "/" + repoName
			}
			fmt.Printf("GitHub仓库 %s 访问被拒绝: %s\n", repoPath, reason)
			c.String(http.StatusForbidden, reason)
			return
		}
	} else {
		c.String(http.StatusForbidden, "无效输入")
		return
	}

	// 将blob链接转换为raw链接
	if githubExps[1].MatchString(rawPath) {
		rawPath = strings.Replace(rawPath, "/blob/", "/raw/", 1)
	}

	ProxyGitHubRequest(c, rawPath)
}

// CheckGitHubURL 检查URL是否匹配GitHub模式
func CheckGitHubURL(u string) []string {
	for _, exp := range githubExps {
		if matches := exp.FindStringSubmatch(u); matches != nil {
			return matches[1:]
		}
	}
	return nil
}

// isTrustedPeer 判断 TCP 直连对端是否为可信反代（私网/本机）。
//
// 用 RemoteAddr 而非 ClientIP：后者已被 X-Forwarded-For 改写成真实客户端
// （公网）地址，用它判断会把正常反代误判为不可信。
func isTrustedPeer(c *gin.Context) bool {
	if c.Request == nil {
		return false
	}
	peer := c.Request.RemoteAddr
	if peer == "" {
		return false
	}
	host, _, err := net.SplitHostPort(peer)
	if err != nil {
		host = peer
	}
	return utils.IsTrustedProxySource(host)
}

// isValidHostHeader 校验 host 是否为合法主机名（可带端口）。
// 拒绝含路径分隔符、空白、控制字符或空值，防止 Header 注入。
func isValidHostHeader(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" || len(host) > 253 {
		return false
	}
	if strings.ContainsAny(host, "/\\ \t\r\n\"'<>") {
		return false
	}
	for _, r := range host {
		if r < 0x21 || r == 0x7f {
			return false
		}
	}
	return true
}

// resolveRedirectLocation 把上游的 Location 解析成绝对 URL。
//
// 上游可能返回相对路径（如 /foo）或协议相对 URL（//host/path）。
// 旧实现直接把它交给 CheckGitHubURL，相对路径既匹配不上白名单，
// 又会在拼接 "/" 时产生 "//..." 这样的协议相对地址（开放重定向风险）。
func resolveRedirectLocation(resp *http.Response, location, requestURL string) (string, bool) {
	loc, err := url.Parse(location)
	if err != nil {
		return "", false
	}
	if loc.IsAbs() {
		// 只接受 http/https，避免 file:// 之类的 scheme
		if loc.Scheme != "http" && loc.Scheme != "https" {
			return "", false
		}
		return loc.String(), true
	}

	base, err := url.Parse(requestURL)
	if err != nil || base.Host == "" {
		// 退而使用 resp.Request.URL 作为 base
		if resp != nil && resp.Request != nil && resp.Request.URL != nil {
			base = resp.Request.URL
		} else {
			return "", false
		}
	}
	return base.ResolveReference(loc).String(), true
}

// proxyRedirectPath 把上游绝对 URL 改写为「经本代理」的相对路径。
// 使用 "/" + 完整 URL 的形式，与 GitHubProxyHandler 的解析约定一致。
func proxyRedirectPath(absURL string) string {
	// 折叠可能的前导斜杠，避免产生协议相对 URL（//host/...）
	return "/" + strings.TrimLeft(absURL, "/")
}

// copyResponseHeaders 把上游响应头复制到下游，跳过逐跳头。
func copyResponseHeaders(c *gin.Context, header http.Header) {
	for key, values := range header {
		if isHopByHopHeader(key) {
			continue
		}
		for _, value := range values {
			c.Header(key, value)
		}
	}
}

// copyLimited 流式复制并限制总字节数，超出返回错误。
//
// 已写出的数据无法回滚，因此超限时只能中断传输并记录日志；
// 这比让 chunked 响应无限占用带宽更可取。
func copyLimited(dst io.Writer, src io.Reader, limit int64) error {
	if limit <= 0 {
		_, err := io.Copy(dst, src)
		return err
	}
	// 多读 1 字节用于判断是否超限
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if n > limit {
		return fmt.Errorf("响应超过大小限制 %d 字节，已中断传输", limit)
	}
	return err
}

// ProxyGitHubRequest 代理GitHub请求
func ProxyGitHubRequest(c *gin.Context, u string) {
	proxyGitHubWithRedirect(c, u, 0)
}

// proxyGitHubWithRedirect 带重定向的GitHub代理请求
func proxyGitHubWithRedirect(c *gin.Context, u string, redirectCount int) {
	const maxRedirects = 20
	if redirectCount > maxRedirects {
		c.String(http.StatusLoopDetected, "重定向次数过多，可能存在循环重定向")
		return
	}

	req, err := http.NewRequest(c.Request.Method, u, c.Request.Body)
	if err != nil {
		c.String(http.StatusInternalServerError, fmt.Sprintf("server error %v", err))
		return
	}

	// 复制请求头
	for key, values := range c.Request.Header {
		// 剥离逐跳头：转发 Connection/Transfer-Encoding 等可能造成
		// 请求走私或 Content-Length 与 Transfer-Encoding 冲突。
		if isHopByHopHeader(key) {
			continue
		}
		// 不把客户端的 X-Forwarded-* 透传给上游，避免影响上游的日志与限流判断
		if strings.HasPrefix(strings.ToLower(key), "x-forwarded-") {
			continue
		}
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	req.Header.Del("Host")

	resp, err := utils.GetGlobalHTTPClient().Do(req)
	if err != nil {
		c.String(http.StatusInternalServerError, fmt.Sprintf("server error %v", err))
		return
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			fmt.Printf("关闭响应体失败: %v\n", err)
		}
	}()

	// 检查并处理被阻止的内容类型。
	// 对所有方法生效：旧实现只拦 GET，HEAD/POST 仍会拿到网页类型响应。
	// 首段需 TrimSpace，避免 "text/html ; charset=utf-8" 这类写法绕过。
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		mediaType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
		if blockedContentTypes[mediaType] {
			c.JSON(http.StatusForbidden, map[string]string{
				"error":   "Content type not allowed",
				"message": "检测到网页类型，本服务不支持加速网页，请检查您的链接是否正确。",
			})
			return
		}
	}

	// 检查文件大小限制
	cfg := config.GetConfig()
	if contentLength := resp.Header.Get("Content-Length"); contentLength != "" {
		if size, err := strconv.ParseInt(contentLength, 10, 64); err == nil && size > int64(cfg.Server.FileSize) {
			c.String(http.StatusRequestEntityTooLarge,
				fmt.Sprintf("文件过大，限制大小: %d MB", int64(cfg.Server.FileSize)/(1024*1024)))
			return
		}
	}

	// 清理安全相关的头
	resp.Header.Del("Content-Security-Policy")
	resp.Header.Del("Referrer-Policy")
	resp.Header.Del("Strict-Transport-Security")

	// 获取真实域名（用于 .sh/.ps1 内的 URL 改写）
	//
	// 只在请求确实来自可信反代时才采信 X-Forwarded-Host：
	// 否则公网客户端可以伪造该头，让改写后的脚本把后续请求指向攻击者域名。
	realHost := c.Request.Host
	if headerHost := c.Request.Header.Get("X-Forwarded-Host"); headerHost != "" && isTrustedPeer(c) {
		realHost = headerHost
	}
	// 校验是合法主机名（不含路径、空白、控制字符），非法则回退到 Host
	if !isValidHostHeader(realHost) {
		realHost = c.Request.Host
	}
	if !strings.HasPrefix(realHost, "http://") && !strings.HasPrefix(realHost, "https://") {
		realHost = "https://" + realHost
	}

	// ---------- 重定向处理（必须在复制响应头之前）----------
	//
	// 旧实现先把上游响应头整体写进 c.Header，再检查 Location 并递归跟随，
	// 导致中间 3xx 的头（Location、Content-Length: 0、Content-Type…）残留到
	// 最终响应，可能让 net/http 截断响应或返回错误的跳转地址。
	if location := resp.Header.Get("Location"); location != "" {
		resolved, ok := resolveRedirectLocation(resp, location, u)
		switch {
		case ok && CheckGitHubURL(resolved) != nil:
			// 仍是受限域名：改写为经本代理的路径，交回客户端
			c.Header("Location", proxyRedirectPath(resolved))
			c.Header("Cache-Control", "no-store")
			c.Status(resp.StatusCode)
			return
		case ok:
			// 解析成功但不在白名单内：不盲目跟随，避免把请求发往任意主机
			c.String(http.StatusForbidden, "重定向目标不受支持")
			return
		default:
			// 无法解析（例如相对路径缺少 Base）：拒绝而非猜测
			fmt.Printf("无法解析重定向 Location %q（base=%q）\n", location, u)
			c.String(http.StatusBadGateway, "Invalid redirect location")
			return
		}
	}

	// ---------- 处理.sh和.ps1文件的智能处理 ----------
	if strings.HasSuffix(strings.ToLower(u), ".sh") || strings.HasSuffix(strings.ToLower(u), ".ps1") {
		isGzipCompressed := resp.Header.Get("Content-Encoding") == "gzip"

		processedBody, processedSize, err := utils.ProcessSmart(resp.Body, isGzipCompressed, realHost)
		if err != nil {
			fmt.Printf("脚本处理失败: %v\n", err)
			c.String(http.StatusBadGateway, "Script processing failed: %v", err)
			return
		}

		// 脚本内容已改写，长度与编码都变了：删掉后由 net/http 自动分块
		if processedSize > 0 {
			resp.Header.Del("Content-Length")
			resp.Header.Del("Content-Encoding")
			// 不要手工设置 Transfer-Encoding，交给 net/http 处理更可靠
		}

		copyResponseHeaders(c, resp.Header)

		c.Status(resp.StatusCode)

		// 输出处理后的内容
		if _, err := io.Copy(c.Writer, processedBody); err != nil {
			return
		}
	} else {
		copyResponseHeaders(c, resp.Header)

		c.Status(resp.StatusCode)

		// 流式转发并按实际字节数限流：
		// 旧实现只看 Content-Length，chunked 响应（无该头）可完全绕过
		// server.fileSize 保护，被用来消耗带宽。
		if err := copyLimited(c.Writer, resp.Body, int64(cfg.Server.FileSize)); err != nil {
			fmt.Printf("转发响应体失败: %v\n", err)
		}
	}
}
