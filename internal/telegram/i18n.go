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

// userLangPref returns the user's explicit language override ("zh", "en") or
// "" when following the Telegram client language_code automatically.
func (b *Bot) userLangPref(ctx context.Context, tg int64) string {
	if tg <= 0 {
		return ""
	}
	if v, ok := b.langPrefs.Load(tg); ok {
		return v.(string)
	}
	var raw string
	err := b.db.QueryRowContext(ctx, "SELECT lang FROM tg_lang_pref WHERE tgid=?", tg).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	if raw != string(langZH) && raw != string(langEN) {
		raw = ""
	}
	v, _ := b.langPrefs.LoadOrStore(tg, raw)
	return v.(string)
}

// setUserLangPref saves an explicit language override ("zh", "en") or clears
// it ("" / "auto") so the bot follows Telegram's language_code again.
func (b *Bot) setUserLangPref(ctx context.Context, tg int64, pref string) error {
	if tg <= 0 {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(pref)) {
	case string(langZH):
		pref = string(langZH)
	case string(langEN):
		pref = string(langEN)
	default:
		pref = ""
	}
	if pref == "" {
		if _, err := b.db.ExecContext(ctx, `DELETE FROM tg_lang_pref WHERE tgid=?`, tg); err != nil {
			return err
		}
		b.langPrefs.Store(tg, "")
		return nil
	}
	if _, err := b.db.ExecContext(ctx, `INSERT INTO tg_lang_pref(tgid,lang) VALUES(?,?) ON CONFLICT(tgid) DO UPDATE SET lang=excluded.lang`, tg, pref); err != nil {
		return err
	}
	b.langPrefs.Store(tg, pref)
	return nil
}

// resolveUserLang remembers the Telegram client's language_code and returns
// the effective interface language (honoring any explicit /settings override).
func (b *Bot) resolveUserLang(ctx context.Context, tg int64, code string) lang {
	detected := langFor(code)
	b.rememberLang(ctx, tg, detected)
	if pref := b.userLangPref(ctx, tg); pref != "" {
		return lang(pref)
	}
	return detected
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
	if _, err := b.db.ExecContext(ctx, `INSERT INTO tg_lang(tgid,lang) VALUES(?,?) ON CONFLICT(tgid) DO UPDATE SET lang=excluded.lang WHERE lang<>excluded.lang`, tg, string(l)); err == nil {
		b.langs.Store(tg, l)
	}
}

// langOf returns the remembered language of a Telegram user (or private
// chat). Group chats and unknown users default to Chinese.
func (b *Bot) langOf(ctx context.Context, tg int64) lang {
	if tg <= 0 {
		return langZH
	}
	if pref := b.userLangPref(ctx, tg); pref != "" {
		return lang(pref)
	}
	if l, ok := b.langs.Load(tg); ok {
		return l.(lang)
	}
	var raw string
	err := b.db.QueryRowContext(ctx, "SELECT lang FROM tg_lang WHERE tgid=?", tg).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return langZH
	}
	l := lang(raw)
	if l != langEN {
		l = langZH
	}
	v, _ := b.langs.LoadOrStore(tg, l)
	return v.(lang)
}
