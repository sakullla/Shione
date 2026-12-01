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

var privateMenu = []menuCommand{
	{"test", "发送订阅或回复配置，预览节点测试"},
	{"invite", "创建一次测试邀请"},
	{"tasks", "查看我的任务和进度"},
	{"report", "下载任务的 PNG 原图"},
	{"rules", "查看常用测试规则"},
	{"stop", "中止执行中的任务"},
	{"cancel", "清除当前草稿"},
	{"start", "打开汐音工作台"},
	{"help", "查看全部命令和用法"},
}
var groupMenu = []menuCommand{
	{"test", "在本话题创建测试"},
	{"invite", "回复成员消息，邀请对方私聊提交订阅"},
	{"help", "查看群组测试用法"},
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
		if !b.setMenu(ctx, "setMyCommands", map[string]any{"scope": map[string]string{"type": scope.name}, "commands": scope.commands}) {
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
