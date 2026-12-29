<div dir="rtl">

<div align="center">

<img src="docs/images/logo.png" alt="PATRIK VPN" width="96" height="96">

# PATRIK VPN

**VPN خصوصی، سریع و صادق — بر پایهٔ WireGuard، با برنامه برای ویندوز، مک، لینوکس و اندروید.**

### [▶ دموی زنده را امتحان کنید](https://abolfazlrwm.github.io/patrik-vpn/)

[English](README.md)

<a href="https://abolfazlrwm.github.io/patrik-vpn/"><img src="docs/images/demo-connected.png" alt="دموی برنامهٔ دسکتاپ PATRIK VPN" width="860"></a>

<img src="docs/images/website-home-fa.png" alt="وب‌سایت PATRIK VPN" width="780">

</div>

## PATRIK VPN چیست؟

یک محصول کامل VPN در یک مخزن: کنترل‌پلین و node agent با Go، موتور اتصال یکپارچه با پیاده‌سازی واقعی
**WireGuard**، **Xray (VLESS / REALITY)** و **OpenVPN**، برنامهٔ دسکتاپ Tauri با سرویس پس‌زمینه، برنامهٔ
اندروید با Kotlin و Compose، وب‌سایت دوزبانه (فارسی راست‌به‌چپ و انگلیسی) با داشبورد کاربر، و پنل مدیریت.

**نسخهٔ اولیه (MVP)** که همین حالا قابل استفاده است: برنامهٔ دسکتاپ را نصب کنید و به **سرور WireGuard
خودتان** وصل شوید — بدون حساب کاربری و بدون بک‌اند PATRIK. سرور با یک دستور راه‌اندازی می‌شود.

## شروع سریع (رایگان، سرور شخصی)

1. **سرور** — روی هر Ubuntu 22.04/24.04 یا Debian 12 با IP عمومی:

<div dir="ltr">

```bash
sudo bash infrastructure/vpn-nodes/patrik-wg.sh install
sudo bash infrastructure/vpn-nodes/patrik-wg.sh add laptop
```

</div>

2. **برنامه** — برنامهٔ ویندوز را نصب کنید، گزینهٔ «Use my own WireGuard server» را بزنید و فایل
   `laptop.conf` را رها کنید.
3. **اتصال.** جزئیات: [docs/QUICKSTART-WINDOWS.md](docs/QUICKSTART-WINDOWS.md) و
   [docs/SERVER-SETUP.md](docs/SERVER-SETUP.md).

> Vercel و سرویس‌های مشابه نمی‌توانند سرور VPN اجرا کنند (UDP و پردازش دائمی ندارند)؛ فقط وب‌سایت
> روی آن‌ها قابل میزبانی است.

## چرا متفاوت است

- **«متصل» یعنی واقعاً متصل:** فقط پس از handshake واقعی WireGuard نمایش داده می‌شود.
- **کلیدها روی دستگاه شما می‌مانند:** با DPAPI ویندوز رمز می‌شوند و هرگز به رابط کاربری یا سروری برنمی‌گردند.
- **جلوگیری از نشت:** DNS از داخل تونل، مسدودسازی نشت IPv6، kill switch، تونل‌زنی جزئی.
- **ادعای صادقانه:** وضعیت تأیید هر قابلیت در [TASKS.md](TASKS.md) ثبت است؛ سرور، ممیزی یا بنچمارک ساختگی وجود ندارد.

## وضعیت پروژه

نسخهٔ **0.1.0 پیش‌انتشار**. نصب‌کننده‌ها امضا ندارند، ممیزی امنیتی مستقل انجام نشده و تونل سراسری ویندوز
با دسترسی مدیر هنوز آزمایش نشده است. جزئیات کامل در [README.md](README.md#project-status)،
[TASKS.md](TASKS.md) و [SECURITY.md](SECURITY.md).

## مجوز

با مجوز [MIT](LICENSE) منتشر شده است.

</div>
