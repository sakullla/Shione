package telegram

import (
	"context"
	"log/slog"
	"time"
)

type menuCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// Menu descriptions stay within 8 Chinese characters.
var privateMenu = []menuCommand{
	{"start", "主页与指引"},
	{"test", "发起测试"},
	{"speed", "下载测速"},
	{"uspeed", "上传测速"},
	{"topo", "拓扑分析"},
	{"re", "复测上次任务"},
	{"subinfo", "订阅流量查询"},
	{"checkslave", "后端健康体检"},
	{"tasks", "任务与报告"},
	{"settings", "偏好与设置"},
	{"help", "使用帮助"},
}
var groupMenu = []menuCommand{
	{"test", "发起测试"},
	{"speed", "下载测速"},
	{"uspeed", "上传测速"},
	{"topo", "拓扑分析"},
	{"re", "复测上次任务"},
	{"subinfo", "订阅流量查询"},
	{"checkslave", "后端健康体检"},
	{"invite", "邀请成员提交"},
	{"help", "群组用法"},
}

// localizedMenu translates a menu for one interface language.
func localizedMenu(l lang, menu []menuCommand) []menuCommand {
	out := make([]menuCommand, len(menu))
	for i, c := range menu {
		out[i] = menuCommand{c.Command, tr(l, c.Description)}
	}
	return out
}

// Menu registration runs alongside polling so a transient Telegram configuration
// failure cannot prevent an already-running conversation from being handled.
func (b *Bot) syncMenu(ctx context.Context) {
	for _, scope := range []struct {
		name     string
		commands []menuCommand
	}{
		{"all_private_chats", privateMenu}, {"all_group_chats", groupMenu},
	} {
		// The default list is Chinese; English clients get their own list.
		if !b.setMenu(ctx, "setMyCommands", map[string]any{"scope": map[string]string{"type": scope.name}, "commands": scope.commands}) {
			return
		}
		if !b.setMenu(ctx, "setMyCommands", map[string]any{"scope": map[string]string{"type": scope.name}, "language_code": "en", "commands": localizedMenu(langEN, scope.commands)}) {
			return
		}
	}
	b.setMenu(ctx, "setChatMenuButton", map[string]any{"menu_button": map[string]string{"type": "commands"}})
}

func (b *Bot) setMenu(ctx context.Context, method string, payload any) bool {
	backoff := time.Second
	for ctx.Err() == nil {
		var ok bool
		err := b.client.call(ctx, method, payload, &ok)
		if err == nil && ok {
			return true
		}
		state, delay := deliveryFault(err)
		if state == "failed" {
			slog.Warn("Telegram menu configuration rejected", "method", method)
			return false
		}
		if delay <= 0 {
			delay = backoff
			backoff = min(time.Minute, 2*backoff)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
	return false
}
