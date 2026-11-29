package lib

import (
	"errors"
	"runtime"
	"strings"

	"github.com/mxschmitt/playwright-go"
	log "github.com/sirupsen/logrus"
)

// webdriverHideScript 关闭 navigator.webdriver 自动化标志。
// 所有会话都由 newPage 创建，脚本在这里统一注入，避免各调用点各写一份、漏掉某一个。
const webdriverHideScript = "Object.defineProperties(navigator, {webdriver:{get:()=>undefined}});"

// newPage 统一创建浏览器上下文与页面。
//
// 除了 NewContext/NewPage，它还负责两件所有会话都必须保持一致的事：
//  1. 注入 navigator.webdriver 隐藏脚本；
//  2. 通过 CDP 覆盖 UA 与 client hints，抹掉 headless shell 的 HeadlessChrome 标记。
//
// 业务代码不要再直接调用 browser.NewContext，否则会绕过第 2 步，
// 让同一进程里出现两种指纹。
func (c *Core) newPage(opts playwright.BrowserNewContextOptions) (playwright.BrowserContext, playwright.Page, error) {
	if c.browser == nil {
		return nil, nil, errors.New("浏览器尚未初始化")
	}

	context, err := c.browser.NewContext(opts)
	if err != nil {
		return nil, nil, err
	}

	if err := context.AddInitScript(playwright.Script{
		Content: playwright.String(webdriverHideScript),
	}); err != nil {
		log.Warnln("[core] 注入 webdriver 隐藏脚本失败:", err.Error())
	}

	page, err := context.NewPage()
	if err != nil {
		_ = context.Close()
		return nil, nil, err
	}

	c.overrideUserAgent(context, page)
	return context, page, nil
}

// overrideUserAgent 用 CDP 把页面级的 UA 与 client hints 换掉。
//
// 只用 context 的 userAgent 选项是不够的：它只改 User-Agent 头，
// sec-ch-ua 仍由浏览器自己生成，照样带 HeadlessChrome，反而造成两个头互相矛盾。
// 必须走 Network.setUserAgentOverride 并传 userAgentMetadata，两者才会同步。
func (c *Core) overrideUserAgent(context playwright.BrowserContext, page playwright.Page) {
	override := c.userAgentOverride()
	if override == nil {
		return
	}

	session, err := context.NewCDPSession(page)
	if err != nil {
		log.Warnln("[core] 建立页面级 CDP 会话失败，UA 未被覆盖:", err.Error())
		return
	}
	// 这里故意不 Detach：覆盖状态挂在会话上，会话一旦断开，
	// 后续导航可能退回原始 headless UA。page 关闭时会话会自行回收。

	_, err = session.Send("Network.setUserAgentOverride", map[string]any{
		"userAgent":         override["userAgent"],
		"platform":          override["platform"],
		"userAgentMetadata": override["metadata"],
	})
	if err != nil {
		log.Warnln("[core] 覆盖 UA 失败:", err.Error())
	}
}

// userAgentOverride 懒加载并缓存覆盖参数，避免每个页面都问一次浏览器。
func (c *Core) userAgentOverride() map[string]any {
	c.uaOnce.Do(func() {
		c.uaOverride = c.buildUserAgentOverride()
	})
	return c.uaOverride
}

// buildUserAgentOverride 以浏览器自报的版本号为准拼出覆盖参数。
// 版本不硬编码：Playwright 升级后 UA 里的版本跟着变，这里自动同步，
// 不会出现"UA 说 141、实际跑 145"这种更明显的破绽。
func (c *Core) buildUserAgentOverride() map[string]any {
	session, err := c.browser.NewBrowserCDPSession()
	if err != nil {
		log.Warnln("[core] 无法建立浏览器级 CDP 会话，跳过 UA 覆盖:", err.Error())
		return nil
	}
	defer func() { _ = session.Detach() }()

	raw, err := session.Send("Browser.getVersion", nil)
	if err != nil {
		log.Warnln("[core] 获取浏览器版本失败，跳过 UA 覆盖:", err.Error())
		return nil
	}

	info, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	ua, _ := info["userAgent"].(string)
	product, _ := info["product"].(string) // 形如 Chrome/145.0.7632.6

	// 有头模式或已经是正常 UA，无需覆盖。
	if !strings.Contains(ua, "HeadlessChrome") {
		return nil
	}

	version := strings.TrimPrefix(product, "Chrome/")
	if version == product || version == "" {
		// product 格式异常时，退回从 UA 里抠版本号。
		if i := strings.Index(ua, "HeadlessChrome/"); i >= 0 {
			version = ua[i+len("HeadlessChrome/"):]
			if j := strings.IndexAny(version, " ;"); j >= 0 {
				version = version[:j]
			}
		}
	}
	major := version
	if i := strings.Index(major, "."); i > 0 {
		major = major[:i]
	}
	if major == "" {
		return nil
	}

	platform, arch, bitness := hintPlatform()
	return map[string]any{
		"userAgent": strings.ReplaceAll(ua, "HeadlessChrome", "Chrome"),
		"platform":  platform,
		"metadata": map[string]any{
			"brands": []map[string]any{
				{"brand": "Chromium", "version": major},
				{"brand": "Not:A-Brand", "version": "99"},
			},
			"fullVersionList": []map[string]any{
				{"brand": "Chromium", "version": version},
				{"brand": "Not:A-Brand", "version": "99.0.0.0"},
			},
			"platform":        platform,
			"platformVersion": "",
			"architecture":    arch,
			"model":           "",
			"mobile":          false,
			"bitness":         bitness,
			"wow64":           false,
		},
	}
}

// hintPlatform 返回 client hints 里的平台、架构与位宽，需与实际运行环境一致。
func hintPlatform() (platform, arch, bitness string) {
	platform = "Linux"
	switch runtime.GOOS {
	case "windows":
		platform = "Windows"
	case "darwin":
		platform = "macOS"
	}

	bitness = "64"
	switch runtime.GOARCH {
	case "amd64":
		arch = "x86"
	case "arm64":
		arch = "arm"
	case "386":
		arch, bitness = "x86", "32"
	case "arm":
		arch, bitness = "arm", "32"
	}
	return platform, arch, bitness
}
