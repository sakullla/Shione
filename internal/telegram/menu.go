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
	{"test", "一键直测"},
	{"preview", "预览微调"},
	{"preset", "快捷方案"},
	{"config", "测试配置"},
	{"style", "报告样式"},
	{"tasks", "我的任务"},
	{"report", "获取报告"},
	{"filter", "节点筛选"},
	{"params", "执行参数"},
	{"rules", "常用规则"},
	{"invite", "快捷提交"},
	{"whoami", "账号身份"},
	{"stop", "中止任务"},
	{"cancel", "清除草稿"},
	{"start", "主页"},
	{"help", "命令列表"},
}
var groupMenu = []menuCommand{
	{"test", "发起测试"},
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
