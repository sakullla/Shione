package engine

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/tideecho/tideecho/internal/model"
)

var youtubeID = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

func youtubePage(u *url.URL) string {
	if u.Scheme != "https" || u.User != nil {
		return ""
	}
	var id string
	switch u.Host {
	case "www.youtube.com", "youtube.com":
		id = u.Query().Get("v")
	case "i.ytimg.com":
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 3 && parts[0] == "vi" {
			id = parts[1]
		}
	case "youtu.be":
		id = strings.Trim(u.Path, "/")
	}
	if youtubeID.MatchString(id) {
		return "https://www.youtube.com/watch?v=" + id
	}
	return ""
}

var biliVideo = regexp.MustCompile("^/video/BV[0-9A-Za-z]{10}/?$")
var tiktokVideo = regexp.MustCompile("^/@[A-Za-z0-9_.]+/video/[0-9]+/?$")

func mediaPage(id string, u *url.URL) string {
	if u.Scheme != "https" || u.User != nil {
		return ""
	}
	switch id {
	case ServiceYouTube:
		return youtubePage(u)
	case ServiceBilibili:
		if u.Host == "www.bilibili.com" && biliVideo.MatchString(u.Path) {
			return "https://www.bilibili.com" + u.Path
		}
	case ServiceTikTok:
		if u.Host == "www.tiktok.com" && tiktokVideo.MatchString(u.Path) {
			return "https://www.tiktok.com" + u.Path
		}
	}
	return ""
}
func serviceHost(host string, domains []string) bool {
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// Chromium uses this transient loopback CONNECT proxy for HTTPS. Even DNS for
// the requested destination uses the node's dialer. Close hijacked sockets on cancellation.
func browserRelay(ctx context.Context, path NodePath, domains []string) (string, func(), error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	relayCtx, cancel := context.WithCancel(ctx)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, err := net.SplitHostPort(r.Host)
		if r.Method != "CONNECT" || err != nil || port != "443" || !serviceHost(host, domains) {
			http.Error(w, "unavailable", 403)
			return
		}
		dest, err := path.DialContext(relayCtx, "tcp", r.Host)
		if err != nil {
			http.Error(w, "upstream unavailable", 502)
			return
		}
		defer dest.Close()
		client, buffer, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		stop := context.AfterFunc(relayCtx, func() { client.Close(); dest.Close() })
		defer stop()
		if _, err = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		if buffer.Flush() != nil {
			return
		}
		go func() { _, _ = io.Copy(dest, buffer.Reader); dest.Close() }()
		_, _ = io.Copy(client, dest)
	})
	go server.Serve(ln)
	return "http://" + ln.Addr().String(), func() { cancel(); server.Close() }, nil
}

type chatSite struct {
	page, editor string
	domains      []string
}

var chatSites = map[string]chatSite{
	ServiceChatGPT: {"https://chatgpt.com/", "#prompt-textarea", []string{"chatgpt.com", "oaistatic.com", "oaiusercontent.com", "openai.com", "challenges.cloudflare.com"}},
	ServiceClaude:  {"https://claude.ai/", "[data-testid=chat-input],.tiptap[contenteditable=true]", []string{"claude.ai", "anthropic.com", "claudeusercontent.com", "challenges.cloudflare.com"}},
	ServiceCopilot: {"https://copilot.microsoft.com/", "textarea#userInput,textarea[data-testid=chat-input]", []string{"copilot.microsoft.com", "bing.com", "bing.net", "microsoftonline.com", "live.com", "microsoft.com"}},
}

func configuredChatSite(id string, u *url.URL) (chatSite, bool) {
	s, ok := chatSites[id]
	return s, ok && u.Scheme == "https" && u.User == nil && "https://"+u.Host+"/" == s.page
}

var browsers = make(chan struct{}, 2)

func browserFeature(ctx context.Context, r *run, id string, u *url.URL) conclusion {
	page := mediaPage(id, u)
	domains := []string{"youtube.com", "ytimg.com", "googlevideo.com", "ggpht.com", "gstatic.com", "googleapis.com"}
	if id == ServiceBilibili {
		domains = []string{"bilibili.com", "hdslb.com", "bilivideo.com", "bilivideo.cn", "biliapi.net"}
	}
	if id == ServiceTikTok {
		domains = []string{"tiktok.com", "tiktokcdn.com", "tiktokv.com", "tiktokcdn-us.com", "ttwstatic.com", "tiktokrow-cdn.com"}
	}
	chat, isChat := configuredChatSite(id, u)
	if isChat {
		page, domains = chat.page, chat.domains
	}
	if page == "" {
		return inconclusive("需配置产品官网或内容页")
	}
	select {
	case browsers <- struct{}{}:
		defer func() { <-browsers }()
	case <-ctx.Done():
		return inconclusive("任务已结束")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	proxy, stop, err := browserRelay(ctx, r.path, domains)
	if err != nil {
		return inconclusive("节点浏览器代理未启动")
	}
	defer stop()
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ProxyServer(proxy), chromedp.Flag("proxy-bypass-list", "<-loopback>"), chromedp.Flag("disable-quic", true), chromedp.Flag("force-webrtc-ip-handling-policy", "disable_non_proxied_udp"), chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"), chromedp.Flag("autoplay-policy", "no-user-gesture-required"), chromedp.Flag("no-sandbox", false))
	if exe := os.Getenv("SHIONE_CHROME"); exe != "" {
		opts = append(opts, chromedp.ExecPath(exe))
	}
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer closeAlloc()
	tab, closeTab := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeTab()
	if err := chromedp.Run(tab); err != nil {
		return inconclusive("浏览器未能启动")
	}
	// Navigate without waiting for every advertising or analytics resource.
	if err := chromedp.Run(tab, chromedp.Evaluate("location.assign("+fmt.Sprintf("%q", page)+")", nil)); err != nil {
		return inconclusive("页面未能打开")
	}
	ticker := time.NewTicker(450 * time.Millisecond)
	defer ticker.Stop()
	sent := false
	nonce := challenge()
	region := ""
	finish := func(c conclusion) conclusion { c.region = region; return c }
	for {
		select {
		case <-ctx.Done():
			return finish(inconclusive("未观察到功能完成"))
		case <-ticker.C:
		}
		var state struct {
			Blocked, Restricted, Login, Editor, Answered, Playing, Unreachable bool
			Region                                                             string
		}
		js := fmt.Sprintf(browserState, page, nonce)
		if err := chromedp.Run(tab, chromedp.Evaluate(js, &state)); err != nil {
			continue
		}
		if state.Unreachable {
			return finish(inconclusive("服务页面未打开"))
		}
		if state.Blocked {
			return finish(inconclusive("需要人机验证"))
		}
		if state.Restricted {
			return finish(conclusion{status: model.StatusRestricted, summary: "服务明确限制地区", evidence: "explicit_region_denial"})
		}
		if !isChat {
			region = countryCode(state.Region)
			if state.Playing {
				return finish(verified("已播放正片", "video_time_advanced"))
			}
		} else {
			if sent && state.Answered {
				return finish(verified("已完成对话", "web_chat_challenge"))
			}
			if state.Editor && !sent {
				err := chromedp.Run(tab, chromedp.SendKeys(chat.editor, "Reply with exactly "+nonce, chromedp.ByQuery), chromedp.KeyEvent("\r"))
				if err == nil {
					sent = true
				}
			} else if !sent && state.Login {
				return finish(inconclusive("匿名对话需登录"))
			}
		}
	}
}

const browserState = `(() => {
 const requested=new URL(%q);
 let editor='#prompt-textarea',assistant='[data-message-author-role=assistant]';
 if(requested.hostname==='claude.ai'){editor='[data-testid=chat-input],.tiptap[contenteditable=true]';assistant='[data-is-streaming] .font-claude-response,[data-testid=assistant-message]'}
 if(requested.hostname==='copilot.microsoft.com'){editor='textarea#userInput,textarea[data-testid=chat-input]';assistant='[data-testid=ai-message]'}
 const text=(document.body?.innerText || '').slice(0,12000);
 const state={
  Unreachable:location.protocol==="chrome-error:",
  Blocked:/verify you are human|verifying you are human|checking your browser|验证您是真人|确认您是真人|unusual traffic/i.test(text)||/just a moment|请稍候/i.test(document.title),
  Restricted:/OpenAI's services are not available in your country|this video is not available in your country/i.test(text),
  Login:!!document.querySelector('form input[type=email]') || /log in to (continue|use chatgpt)|sign in to continue|continue with google|continue with email/i.test(text),
  Editor:location.origin===requested.origin && !!document.querySelector(editor),
  Answered:location.origin===requested.origin && Array.from(document.querySelectorAll(assistant)).some(x=>x.innerText.trim()=== %q),
  Region:'', Playing:false
 };
 let v=null;
 if(location.hostname==='www.youtube.com'){
  state.Region=window.ytcfg?.get?.('GL') || '';
  const p=document.querySelector('#movie_player');
  const wanted=new URL(location.href).searchParams.get('v');
  if(p && !p.classList.contains('ad-showing') && wanted===requested.searchParams.get('v') && p.getVideoData?.()?.video_id===wanted)v=p.querySelector('video');
 }else if(location.origin===requested.origin && location.pathname.replace(/\/$/,'')===requested.pathname.replace(/\/$/,'')){
  if(location.hostname==='www.bilibili.com')v=document.querySelector('.bpx-player-video-wrap video');
  if(location.hostname==='www.tiktok.com')v=document.querySelector('[data-e2e=browse-video] video');
 }
 if(v && v.currentSrc && v.getBoundingClientRect().width>0){
   v.muted=true;
   if(v.paused){v.play().catch(()=>{});}
   const now=performance.now();
   const last=window.__shioneFrame;
   if(last && last.source===v.currentSrc && !v.paused && !v.seeking && v.readyState>=3 && v.currentTime-last.time>=0.4 && now-last.now>=350)state.Playing=true;
   if(!last || last.source!==v.currentSrc || now-last.now>2500)window.__shioneFrame={source:v.currentSrc,time:v.currentTime,now};
 }
 return state;
})()`
