package notify

import (
	"encoding/base64"
	"fmt"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// Template identifiers.
const (
	TplVerifyEmail     = "verify_email"
	TplResetPassword   = "reset_password"
	TplPasswordChanged = "password_changed"
	TplNewDevice       = "new_device"
)

type template struct{ subject, body string }

var templates = map[string]map[string]template{
	"en": {
		TplVerifyEmail: {"Verify your PATRIK VPN e-mail address",
			"Welcome to PATRIK VPN.\n\nConfirm your e-mail address by opening this link (valid for 24 hours):\n%s\n\nIf you did not create an account, ignore this message."},
		TplResetPassword: {"Reset your PATRIK VPN password",
			"A password reset was requested for your account.\n\nOpen this link within 1 hour to choose a new password:\n%s\n\nIf you did not request this, you can ignore this message; your password stays unchanged."},
		TplPasswordChanged: {"Your PATRIK VPN password was changed",
			"The password for your PATRIK VPN account was changed and other sessions were signed out.\n\nIf this was not you, reset your password immediately: %s"},
		TplNewDevice: {"New device added to your PATRIK VPN account",
			"A new device (%s) was added to your account.\n\nIf this was not you, revoke it and change your password: %s"},
	},
	"fa": {
		TplVerifyEmail: {"تأیید ایمیل حساب PATRIK VPN",
			"به PATRIK VPN خوش آمدید.\n\nبرای تأیید نشانی ایمیل خود این پیوند را باز کنید (اعتبار: ۲۴ ساعت):\n%s\n\nاگر شما حسابی نساخته‌اید، این پیام را نادیده بگیرید."},
		TplResetPassword: {"بازنشانی گذرواژهٔ PATRIK VPN",
			"درخواست بازنشانی گذرواژه برای حساب شما ثبت شد.\n\nظرف ۱ ساعت این پیوند را باز کنید:\n%s\n\nاگر این درخواست از طرف شما نبوده، این پیام را نادیده بگیرید."},
		TplPasswordChanged: {"گذرواژهٔ PATRIK VPN شما تغییر کرد",
			"گذرواژهٔ حساب شما تغییر کرد و نشست‌های دیگر خارج شدند.\n\nاگر این کار را شما انجام نداده‌اید، فوراً گذرواژه را بازنشانی کنید: %s"},
		TplNewDevice: {"دستگاه جدید به حساب PATRIK VPN افزوده شد",
			"دستگاه جدیدی (%s) به حساب شما افزوده شد.\n\nاگر این کار شما نبوده، آن را لغو و گذرواژه را تغییر دهید: %s"},
	},
}

// Render returns a localized message. Unknown locales fall back to English.
func Render(locale, tpl, to string, args ...any) Message {
	set, ok := templates[locale]
	if !ok {
		set = templates["en"]
	}
	t := set[tpl]
	return Message{To: to, Subject: t.subject, Text: fmt.Sprintf(t.body, args...)}
}
