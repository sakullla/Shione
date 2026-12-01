package telegram

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// lang is the interface language of one Telegram user. Chinese source strings
// are the catalog keys; English is looked up from enDict and falls back to the
// Chinese source when a phrase has no translation.
type lang string

const (
	langZH lang = "zh"
	langEN lang = "en"
)

// langFor maps a Telegram language_code: empty or zh* is Chinese, anything
// else is English.
func langFor(code string) lang {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" || strings.HasPrefix(code, "zh") {
		return langZH
	}
	return langEN
}

func tr(l lang, zh string) string {
	if l == langEN {
		if en, ok := enDict[zh]; ok {
			return en
		}
	}
	return zh
}

func trf(l lang, zh string, args ...any) string { return fmt.Sprintf(tr(l, zh), args...) }

// listJoin joins display names with the separator of the language.
func listJoin(l lang, names []string) string {
	if l == langEN {
		return strings.Join(names, ", ")
	}
	return strings.Join(names, "、")
}

// rememberLang records the language of the latest update from a user, so
// background deliveries (progress cards, report captions) speak it too.
func (b *Bot) rememberLang(ctx context.Context, tg int64, l lang) {
	if tg <= 0 {
		return
	}
	if old, ok := b.langs.Load(tg); ok && old.(lang) == l {
		return
	}
	b.langs.Store(tg, l)
	_, _ = b.db.ExecContext(ctx, `INSERT INTO tg_lang(tgid,lang) VALUES(?,?) ON CONFLICT(tgid) DO UPDATE SET lang=excluded.lang`, tg, string(l))
}

// langOf returns the remembered language of a Telegram user (or private
// chat). Group chats and unknown users default to Chinese.
func (b *Bot) langOf(ctx context.Context, tg int64) lang {
	if tg <= 0 {
		return langZH
	}
	if l, ok := b.langs.Load(tg); ok {
		return l.(lang)
	}
	var raw string
	err := b.db.QueryRowContext(ctx, "SELECT lang FROM tg_lang WHERE tgid=?", tg).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			b.langs.Store(tg, langZH)
		}
		return langZH
	}
	l := lang(raw)
	if l != langEN {
		l = langZH
	}
	b.langs.Store(tg, l)
	return l
}
