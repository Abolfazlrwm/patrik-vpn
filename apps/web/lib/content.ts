import type { Locale } from "@patrik/i18n";

// Public-site copy. Every statement describes implemented behaviour; claims
// that depend on deployment (server locations, prices) are loaded live.

export interface Section {
  heading: string;
  body?: string[];
  bullets?: string[];
}

export interface Page {
  title: string;
  intro: string;
  sections: Section[];
}

export type PageKey = "features" | "security" | "privacy" | "platforms" | "docs" | "faq" | "terms" | "privacyPolicy" | "contact";

export interface SiteCopy {
  hero: { title: string; subtitle: string; download: string; pricing: string; previewConnected: string; previewServer: string };
  highlights: { title: string; text: string }[];
  networkTitle: string;
  networkText: string;
  protocolsTitle: string;
  protocols: { name: string; text: string }[];
  devicesTitle: string;
  devicesText: string;
  faqTitle: string;
  pricingTitle: string;
  pricingNote: string;
  pricingUnavailable: string;
  choosePlan: string;
  devicesLabel: string;
  dataLabel: string;
  multihopLabel: string;
  obfuscationLabel: string;
  statusTitle: string;
  statusIntro: string;
  statusApi: string;
  statusServers: string;
  statusUnavailable: string;
  downloadTitle: string;
  downloadIntro: string;
  downloadNotPublished: string;
  ownServerTitle: string;
  ownServerBody: string;
  downloadBuild: string;
  pages: Record<PageKey, Page>;
  footerNote: string;
}

const en: SiteCopy = {
  hero: {
    title: "Private, fast and honest VPN.",
    subtitle: "PATRIK VPN encrypts your traffic with WireGuard, keeps DNS inside the tunnel and blocks leaks — with keys generated on your device and no browsing logs.",
    download: "Download the app",
    pricing: "See plans",
    previewConnected: "Connected",
    previewServer: "Fastest server · WireGuard",
  },
  highlights: [
    { title: "WireGuard at the core", text: "Modern cryptography (Curve25519, ChaCha20-Poly1305). Your private key is generated on your device and never sent to us." },
    { title: "No browsing logs", text: "We never record the sites you visit or your DNS queries. Usage counters are aggregated per month only to enforce plan limits." },
    { title: "Leak protection", text: "DNS through the tunnel resolver, IPv6 routed into the tunnel, and a firewall kill switch on Windows, macOS and Linux." },
    { title: "Works on restrictive networks", text: "Optional WireGuard-over-VLESS transports (REALITY, TLS, WebSocket) for networks that block VPN traffic." },
    { title: "Multi-hop", text: "Premium plans can chain two servers with two independent WireGuard encryption layers." },
    { title: "Automatic failover", text: "If a server stops responding the app reconnects to the next best server while the kill switch keeps traffic blocked." },
  ],
  networkTitle: "Server network",
  networkText: "Server locations, availability and load come live from our infrastructure. See the current list on the Status page — we do not advertise locations we do not run.",
  protocolsTitle: "Protocols",
  protocols: [
    { name: "WireGuard (UDP)", text: "Default. Fastest option on most networks." },
    { name: "WireGuard over VLESS + REALITY", text: "Looks like an ordinary TLS connection to a real website." },
    { name: "WireGuard over VLESS + TLS / WebSocket", text: "Standard TLS transports, CDN-compatible with WebSocket." },
    { name: "OpenVPN profile import", text: "Desktop apps can run imported OpenVPN client profiles through the official OpenVPN client." },
  ],
  devicesTitle: "Apps for your devices",
  devicesText: "Windows, macOS and Linux desktop apps and an Android app, all managed from one account.",
  faqTitle: "Frequently asked questions",
  pricingTitle: "Plans",
  pricingNote: "Prices and limits are loaded from the service. Cancel any time; you keep Premium until the end of the paid period.",
  pricingUnavailable: "Plans could not be loaded right now. Please try again later.",
  choosePlan: "Choose plan",
  devicesLabel: "devices",
  dataLabel: "data per month",
  multihopLabel: "Multi-hop",
  obfuscationLabel: "Obfuscated transports",
  statusTitle: "Service status",
  statusIntro: "Live view of API health and VPN server availability.",
  statusApi: "API",
  statusServers: "Servers online",
  statusUnavailable: "Status information is unavailable.",
  downloadTitle: "Download PATRIK VPN",
  downloadIntro: "Install the app, sign in, and your device is registered with a key generated locally.",
  downloadNotPublished: "Signed release builds have not been published yet. You can build every app from source today.",
  ownServerTitle: "Free MVP: bring your own WireGuard server",
  ownServerBody: "Accounts and paid plans are not open yet. The desktop app already connects to any WireGuard server you control — set one up with a single command and import its .conf file.",
  downloadBuild: "Build instructions",
  footerNote: "PATRIK VPN has not yet completed an independent security audit.",
  pages: {
    features: {
      title: "Features",
      intro: "Everything below is implemented in the current apps and service.",
      sections: [
        { heading: "Connection", bullets: ["WireGuard tunnels with automatic server selection based on measured latency, load and health", "Automatic reconnection and failover to the next server", "Multi-hop (entry + exit) with two encryption layers on eligible plans", "Obfuscated VLESS transports for restrictive networks"] },
        { heading: "Protection", bullets: ["Kill switch (Windows WFP, Linux nftables, macOS pf)", "DNS through the tunnel; optional strict DNS that blocks other resolvers", "IPv6 leak protection", "Crash-safe: after an unexpected exit the kill switch stays engaged until you decide"] },
        { heading: "Control", bullets: ["Address-based split tunneling on desktop; per-app split tunneling on Android", "Three privacy modes with documented settings", "Live traffic counters measured on your device", "Built-in diagnostics for handshake, DNS and leak checks"] },
        { heading: "Account", bullets: ["Two-factor authentication with recovery codes", "Device management with one-click revocation", "Data export and account deletion", "English and Persian interfaces"] },
      ],
    },
    security: {
      title: "Security",
      intro: "How PATRIK VPN protects your account, keys and traffic.",
      sections: [
        { heading: "Keys stay on your device", body: ["Each device creates its own WireGuard key pair. Only the public key is sent to our servers. On Windows the private key file is additionally encrypted with DPAPI; on macOS and Linux it is readable by the system service only."] },
        { heading: "Account security", bullets: ["Passwords hashed with Argon2id (OWASP parameters)", "Optional TOTP two-factor authentication with single-use recovery codes", "Short-lived access tokens; refresh tokens rotate on every use and reuse revokes the session", "Brute-force protection: rate limits and temporary account lockout", "Administrative access requires two-factor authentication"] },
        { heading: "Infrastructure", bullets: ["VPN nodes pull their configuration over TLS; they expose no management port", "Node credentials and enrollment tokens are stored only as hashes", "Administrative actions are written to an append-only audit log"] },
        { heading: "Limitations we tell you about", bullets: ["No independent security audit has been completed yet", "On Windows the kill switch cannot yet be combined with LAN access or obfuscated transports", "Per-app split tunneling is only available on Android"] },
        { heading: "Reporting a vulnerability", body: ["Please report security issues privately to the address listed in our SECURITY.md. We do not take legal action against good-faith research."] },
      ],
    },
    privacy: {
      title: "Privacy",
      intro: "We built PATRIK VPN to know as little about you as possible.",
      sections: [
        { heading: "What we never store", bullets: ["Websites, destinations or traffic contents", "DNS queries (our resolvers do not log queries)", "Your full IP address (security events keep only a /24 or /48 prefix)"] },
        { heading: "What we store and why", bullets: ["E-mail address and password hash — to run your account", "Device names and public keys — to authorize your devices", "Monthly byte totals per account — only to enforce plan data limits", "Hourly traffic totals per server (not per user) — for capacity planning", "Optional connection history (off by default, kept 30 days) — only if you turn it on"] },
        { heading: "Your controls", bullets: ["Download all data we hold about you from the dashboard", "Delete your account at any time", "Turn analytics and marketing e-mail on or off"] },
      ],
    },
    platforms: {
      title: "Supported platforms",
      intro: "Feature availability differs by operating system. This table is kept accurate to the current apps.",
      sections: [
        { heading: "Windows 10 / 11", bullets: ["WireGuard via Wintun", "Kill switch and strict DNS via the Windows Filtering Platform", "Address-based split tunneling"] },
        { heading: "macOS", bullets: ["WireGuard via utun", "Kill switch via pf", "Address-based split tunneling"] },
        { heading: "Linux", bullets: ["WireGuard via TUN", "Kill switch via nftables; DNS via systemd-resolved", "Address-based split tunneling"] },
        { heading: "Android 9+", bullets: ["Official WireGuard Android backend with VpnService", "Per-app split tunneling", "Kill switch through Android's Always-on VPN + Block connections without VPN"] },
      ],
    },
    docs: {
      title: "Documentation",
      intro: "Getting started and troubleshooting.",
      sections: [
        { heading: "Getting started", bullets: ["Create an account and verify your e-mail address", "Install the app for your platform and sign in", "Press Connect — the fastest server is chosen automatically"] },
        { heading: "Choosing a protocol", body: ["Use WireGuard by default. If your network blocks VPN traffic, choose a VLESS transport (Premium). REALITY is the most resistant to blocking."] },
        { heading: "Privacy modes", bullets: ["Standard: tunnel + tunnel DNS + IPv6 protection, kill switch off", "Enhanced: adds kill switch, strict DNS and weekly key rotation", "Maximum: adds LAN blocking, multi-hop and obfuscation where available"] },
        { heading: "Troubleshooting", bullets: ["Open Diagnostics in the app to check the handshake, DNS and leak protection", "If the app says the service is not running, reinstall it to restore the system service", "Corporate networks may block UDP — try a VLESS transport"] },
      ],
    },
    faq: {
      title: "FAQ",
      intro: "",
      sections: [
        { heading: "Do you keep logs?", body: ["We do not log browsing activity or DNS queries. See the Privacy page for the exact list of data we keep."] },
        { heading: "How many devices can I use?", body: ["The device limit depends on your plan and is shown on the Pricing page."] },
        { heading: "What happens if the VPN drops?", body: ["The app reconnects automatically. With the kill switch on, traffic stays blocked until the tunnel is back."] },
        { heading: "Has PATRIK VPN been audited?", body: ["Not yet. We will publish the report when an independent audit is complete."] },
        { heading: "Can I cancel?", body: ["Yes. You keep Premium until the end of the paid period and then move to the Free plan."] },
      ],
    },
    terms: {
      title: "Terms of Service",
      intro: "These terms are a template and must be reviewed by counsel before launch.",
      sections: [
        { heading: "Use of the service", body: ["You may use PATRIK VPN for lawful purposes. You may not use it to attack systems, send spam, or infringe the rights of others."] },
        { heading: "Accounts", body: ["You are responsible for keeping your credentials secure. We may suspend accounts that abuse the service."] },
        { heading: "Subscriptions", body: ["Paid plans renew until canceled. Cancellation takes effect at the end of the current period."] },
        { heading: "No warranty", body: ["The service is provided as is. Availability of specific servers is not guaranteed."] },
      ],
    },
    privacyPolicy: {
      title: "Privacy Policy",
      intro: "This policy is a template aligned with the system's actual data handling and must be reviewed by counsel before launch.",
      sections: [
        { heading: "Data controller", body: ["The operator of this deployment. Contact details are on the Contact page."] },
        { heading: "Data we process", bullets: ["Account: e-mail, password hash, optional display name, language and time zone", "Devices: name, platform, WireGuard public key, app version, last seen time", "Security: session records and security events with coarse IP prefixes (/24, /48)", "Billing: plan, subscription status, invoices (card data is handled by the payment provider)", "Usage: monthly byte totals per account; optional 30-day connection history"] },
        { heading: "Retention", bullets: ["Connection history: 30 days", "Security events: 90 days", "Administrative audit log: 1 year", "Deleted accounts are anonymized immediately; invoices are kept as required by law"] },
        { heading: "Your rights", body: ["Export or delete your data from the dashboard, or contact us."] },
      ],
    },
    contact: {
      title: "Contact",
      intro: "Customers can open a support ticket from the dashboard. For security reports see SECURITY.md.",
      sections: [{ heading: "Support", body: ["Signed-in users get the fastest answers through support tickets in the dashboard."] }],
    },
  },
};

const fa: SiteCopy = {
  hero: {
    title: "VPN خصوصی، سریع و صادق.",
    subtitle: "PATRIK VPN ترافیک شما را با WireGuard رمزنگاری می‌کند، DNS را درون تونل نگه می‌دارد و از نشت جلوگیری می‌کند؛ کلیدها روی دستگاه خودتان ساخته می‌شوند و هیچ گزارشی از وب‌گردی ثبت نمی‌شود.",
    download: "دانلود برنامه",
    pricing: "مشاهدهٔ طرح‌ها",
    previewConnected: "متصل",
    previewServer: "سریع‌ترین سرور · WireGuard",
  },
  highlights: [
    { title: "هستهٔ WireGuard", text: "رمزنگاری مدرن (Curve25519 و ChaCha20-Poly1305). کلید خصوصی روی دستگاه شما ساخته می‌شود و هرگز برای ما ارسال نمی‌شود." },
    { title: "بدون ثبت وب‌گردی", text: "ما سایت‌هایی که می‌بینید یا درخواست‌های DNS شما را ثبت نمی‌کنیم. شمارندهٔ مصرف فقط به‌صورت ماهانه و برای اعمال سقف طرح نگه‌داری می‌شود." },
    { title: "جلوگیری از نشت", text: "DNS از طریق سرور تونل، هدایت IPv6 به درون تونل و کلید قطع اضطراری مبتنی بر دیوارهٔ آتش در ویندوز، مک و لینوکس." },
    { title: "کارکرد در شبکه‌های محدود", text: "انتقال اختیاری WireGuard روی VLESS (REALITY، TLS و WebSocket) برای شبکه‌هایی که ترافیک VPN را مسدود می‌کنند." },
    { title: "چندمرحله‌ای", text: "طرح‌های پریمیوم می‌توانند دو سرور را با دو لایهٔ مستقل رمزنگاری WireGuard زنجیر کنند." },
    { title: "جابه‌جایی خودکار", text: "اگر سروری پاسخ ندهد، برنامه به بهترین سرور بعدی وصل می‌شود و کلید قطع اضطراری در این مدت ترافیک را مسدود نگه می‌دارد." },
  ],
  networkTitle: "شبکهٔ سرورها",
  networkText: "مکان، دسترس‌پذیری و بار سرورها به‌صورت زنده از زیرساخت ما خوانده می‌شود. فهرست فعلی را در صفحهٔ وضعیت ببینید؛ ما مکانی را که سرور نداریم تبلیغ نمی‌کنیم.",
  protocolsTitle: "پروتکل‌ها",
  protocols: [
    { name: "WireGuard (UDP)", text: "پیش‌فرض. سریع‌ترین گزینه در بیشتر شبکه‌ها." },
    { name: "WireGuard روی VLESS + REALITY", text: "شبیه یک اتصال TLS معمولی به یک وب‌سایت واقعی." },
    { name: "WireGuard روی VLESS + TLS / WebSocket", text: "انتقال‌های استاندارد TLS؛ سازگار با CDN در حالت WebSocket." },
    { name: "وارد کردن نمایهٔ OpenVPN", text: "برنامه‌های دسکتاپ می‌توانند نمایه‌های OpenVPN را با کلاینت رسمی OpenVPN اجرا کنند." },
  ],
  devicesTitle: "برنامه برای دستگاه‌های شما",
  devicesText: "برنامه‌های ویندوز، مک و لینوکس و برنامهٔ اندروید؛ همه با یک حساب مدیریت می‌شوند.",
  faqTitle: "پرسش‌های متداول",
  pricingTitle: "طرح‌ها",
  pricingNote: "قیمت‌ها و سقف‌ها از سرویس خوانده می‌شوند. هر زمان می‌توانید لغو کنید و تا پایان دورهٔ پرداخت‌شده پریمیوم می‌مانید.",
  pricingUnavailable: "اکنون امکان بارگذاری طرح‌ها نیست. لطفاً بعداً دوباره تلاش کنید.",
  choosePlan: "انتخاب طرح",
  devicesLabel: "دستگاه",
  dataLabel: "داده در ماه",
  multihopLabel: "چندمرحله‌ای",
  obfuscationLabel: "انتقال‌های مبهم‌سازی‌شده",
  statusTitle: "وضعیت سرویس",
  statusIntro: "نمای زندهٔ سلامت API و دسترس‌پذیری سرورهای VPN.",
  statusApi: "API",
  statusServers: "سرورهای در دسترس",
  statusUnavailable: "اطلاعات وضعیت در دسترس نیست.",
  downloadTitle: "دانلود PATRIK VPN",
  downloadIntro: "برنامه را نصب کنید و وارد شوید؛ دستگاه شما با کلیدی که همان‌جا ساخته می‌شود ثبت می‌شود.",
  downloadNotPublished: "نسخه‌های امضاشدهٔ رسمی هنوز منتشر نشده‌اند. همین حالا می‌توانید همهٔ برنامه‌ها را از کد منبع بسازید.",
  ownServerTitle: "نسخهٔ اولیهٔ رایگان: سرور WireGuard خودتان",
  ownServerBody: "حساب کاربری و طرح‌های پولی هنوز فعال نشده‌اند. برنامهٔ دسکتاپ همین حالا به هر سرور WireGuard که در اختیار دارید وصل می‌شود؛ سرور را با یک دستور بسازید و فایل ‎.conf‎ آن را وارد کنید.",
  downloadBuild: "راهنمای ساخت",
  footerNote: "PATRIK VPN هنوز ممیزی امنیتی مستقل را تکمیل نکرده است.",
  pages: {
    features: {
      title: "امکانات",
      intro: "همهٔ موارد زیر در برنامه‌ها و سرویس فعلی پیاده‌سازی شده‌اند.",
      sections: [
        { heading: "اتصال", bullets: ["تونل WireGuard با انتخاب خودکار سرور بر پایهٔ تأخیر، بار و سلامت", "اتصال دوبارهٔ خودکار و جابه‌جایی به سرور بعدی", "چندمرحله‌ای (ورودی + خروجی) با دو لایهٔ رمزنگاری در طرح‌های واجد شرایط", "انتقال‌های مبهم‌سازی‌شدهٔ VLESS برای شبکه‌های محدود"] },
        { heading: "محافظت", bullets: ["کلید قطع اضطراری (WFP در ویندوز، nftables در لینوکس، pf در مک)", "DNS از طریق تونل و حالت سخت‌گیرانه برای مسدودسازی سرورهای دیگر", "جلوگیری از نشت IPv6", "ایمن در برابر خرابی: پس از خروج غیرمنتظره کلید قطع فعال می‌ماند تا خودتان تصمیم بگیرید"] },
        { heading: "کنترل", bullets: ["تونل‌زنی جداگانه بر پایهٔ نشانی در دسکتاپ و بر پایهٔ برنامه در اندروید", "سه حالت حریم خصوصی با تنظیمات مستند", "شمارنده‌های زندهٔ ترافیک که روی دستگاه شما اندازه‌گیری می‌شوند", "عیب‌یابی داخلی برای دست‌دهی، DNS و نشت"] },
        { heading: "حساب کاربری", bullets: ["احراز هویت دومرحله‌ای با کدهای بازیابی", "مدیریت دستگاه‌ها و لغو دسترسی با یک کلیک", "دریافت داده‌ها و حذف حساب", "رابط فارسی و انگلیسی"] },
      ],
    },
    security: {
      title: "امنیت",
      intro: "PATRIK VPN چگونه از حساب، کلیدها و ترافیک شما محافظت می‌کند.",
      sections: [
        { heading: "کلیدها روی دستگاه شما می‌مانند", body: ["هر دستگاه جفت‌کلید WireGuard خود را می‌سازد و فقط کلید عمومی به سرورهای ما فرستاده می‌شود. در ویندوز فایل کلید خصوصی با DPAPI نیز رمزنگاری می‌شود و در مک و لینوکس فقط سرویس سیستمی به آن دسترسی دارد."] },
        { heading: "امنیت حساب", bullets: ["درهم‌سازی گذرواژه با Argon2id (پارامترهای OWASP)", "احراز هویت دومرحله‌ای TOTP با کدهای بازیابی یک‌بارمصرف", "توکن‌های دسترسی کوتاه‌عمر؛ توکن نوسازی با هر استفاده عوض می‌شود و استفادهٔ دوباره نشست را باطل می‌کند", "محافظت در برابر حدس‌زنی: محدودیت نرخ و قفل موقت حساب", "دسترسی مدیریتی نیازمند احراز هویت دومرحله‌ای است"] },
        { heading: "زیرساخت", bullets: ["سرورهای VPN پیکربندی را روی TLS دریافت می‌کنند و درگاه مدیریتی باز ندارند", "اعتبارنامه‌ها و توکن‌های ثبت سرور فقط به‌صورت درهم‌سازی‌شده ذخیره می‌شوند", "اقدامات مدیریتی در گزارش ممیزی غیرقابل‌تغییر ثبت می‌شوند"] },
        { heading: "محدودیت‌هایی که اعلام می‌کنیم", bullets: ["هنوز هیچ ممیزی امنیتی مستقلی تکمیل نشده است", "در ویندوز کلید قطع اضطراری هنوز با دسترسی شبکهٔ محلی یا انتقال‌های مبهم‌سازی‌شده ترکیب نمی‌شود", "تونل‌زنی جداگانه بر پایهٔ برنامه فقط در اندروید در دسترس است"] },
        { heading: "گزارش آسیب‌پذیری", body: ["لطفاً مشکلات امنیتی را به‌صورت خصوصی به نشانی درج‌شده در SECURITY.md گزارش دهید. ما علیه پژوهش‌های با حسن نیت اقدام حقوقی نمی‌کنیم."] },
      ],
    },
    privacy: {
      title: "حریم خصوصی",
      intro: "PATRIK VPN را طوری ساخته‌ایم که تا حد امکان کمتر دربارهٔ شما بداند.",
      sections: [
        { heading: "آنچه هرگز ذخیره نمی‌کنیم", bullets: ["وب‌سایت‌ها، مقصدها یا محتوای ترافیک", "درخواست‌های DNS (سرورهای DNS ما گزارش نمی‌گیرند)", "نشانی IP کامل شما (رویدادهای امنیتی فقط پیشوند ‎/24 یا ‎/48 را نگه می‌دارند)"] },
        { heading: "آنچه ذخیره می‌کنیم و چرا", bullets: ["نشانی ایمیل و درهم‌سازی گذرواژه برای ادارهٔ حساب", "نام دستگاه‌ها و کلیدهای عمومی برای مجوزدهی به دستگاه‌ها", "مجموع ماهانهٔ مصرف هر حساب فقط برای اعمال سقف دادهٔ طرح", "مجموع ساعتی ترافیک هر سرور (نه هر کاربر) برای برنامه‌ریزی ظرفیت", "تاریخچهٔ اختیاری اتصال (به‌طور پیش‌فرض خاموش، ۳۰ روز) فقط در صورت روشن کردن"] },
        { heading: "کنترل‌های شما", bullets: ["دریافت همهٔ داده‌های شما از داشبورد", "حذف حساب در هر زمان", "روشن یا خاموش کردن آمار و ایمیل‌های تبلیغاتی"] },
      ],
    },
    platforms: {
      title: "سکوهای پشتیبانی‌شده",
      intro: "امکانات بسته به سیستم‌عامل متفاوت است. این جدول با برنامه‌های فعلی مطابقت دارد.",
      sections: [
        { heading: "ویندوز ۱۰ / ۱۱", bullets: ["WireGuard با Wintun", "کلید قطع و DNS سخت‌گیرانه با Windows Filtering Platform", "تونل‌زنی جداگانه بر پایهٔ نشانی"] },
        { heading: "macOS", bullets: ["WireGuard با utun", "کلید قطع با pf", "تونل‌زنی جداگانه بر پایهٔ نشانی"] },
        { heading: "لینوکس", bullets: ["WireGuard با TUN", "کلید قطع با nftables و DNS با systemd-resolved", "تونل‌زنی جداگانه بر پایهٔ نشانی"] },
        { heading: "اندروید ۹ به بالا", bullets: ["پشتیبان رسمی WireGuard اندروید با VpnService", "تونل‌زنی جداگانه بر پایهٔ برنامه", "کلید قطع از طریق VPN همیشه‌روشن و مسدودسازی اتصال بدون VPN در اندروید"] },
      ],
    },
    docs: {
      title: "راهنما",
      intro: "شروع کار و رفع اشکال.",
      sections: [
        { heading: "شروع کار", bullets: ["حساب بسازید و ایمیل خود را تأیید کنید", "برنامهٔ سیستم‌عامل خود را نصب کنید و وارد شوید", "دکمهٔ اتصال را بزنید؛ سریع‌ترین سرور خودکار انتخاب می‌شود"] },
        { heading: "انتخاب پروتکل", body: ["به‌طور پیش‌فرض از WireGuard استفاده کنید. اگر شبکهٔ شما VPN را مسدود می‌کند، یکی از انتقال‌های VLESS (پریمیوم) را انتخاب کنید. REALITY بیشترین مقاومت را در برابر مسدودسازی دارد."] },
        { heading: "حالت‌های حریم خصوصی", bullets: ["استاندارد: تونل، DNS تونل و جلوگیری از نشت IPv6، بدون کلید قطع", "پیشرفته: افزودن کلید قطع، DNS سخت‌گیرانه و تعویض هفتگی کلید", "حداکثر: افزودن مسدودسازی شبکهٔ محلی، چندمرحله‌ای و مبهم‌سازی در صورت امکان"] },
        { heading: "رفع اشکال", bullets: ["بخش عیب‌یابی برنامه را برای بررسی دست‌دهی، DNS و نشت باز کنید", "اگر برنامه می‌گوید سرویس در حال اجرا نیست، برنامه را دوباره نصب کنید", "شبکه‌های سازمانی ممکن است UDP را مسدود کنند؛ یک انتقال VLESS را امتحان کنید"] },
      ],
    },
    faq: {
      title: "پرسش‌های متداول",
      intro: "",
      sections: [
        { heading: "آیا گزارش نگه می‌دارید؟", body: ["ما فعالیت وب‌گردی یا درخواست‌های DNS را ثبت نمی‌کنیم. فهرست دقیق داده‌های نگه‌داری‌شده در صفحهٔ حریم خصوصی آمده است."] },
        { heading: "با چند دستگاه می‌توانم استفاده کنم؟", body: ["سقف دستگاه به طرح شما بستگی دارد و در صفحهٔ قیمت‌ها نمایش داده می‌شود."] },
        { heading: "اگر VPN قطع شود چه می‌شود؟", body: ["برنامه خودکار دوباره وصل می‌شود. با کلید قطع اضطراری، ترافیک تا برقراری دوبارهٔ تونل مسدود می‌ماند."] },
        { heading: "آیا PATRIK VPN ممیزی شده است؟", body: ["هنوز نه. پس از تکمیل ممیزی مستقل، گزارش آن را منتشر می‌کنیم."] },
        { heading: "آیا می‌توانم لغو کنم؟", body: ["بله. تا پایان دورهٔ پرداخت‌شده پریمیوم می‌مانید و سپس به طرح رایگان منتقل می‌شوید."] },
      ],
    },
    terms: {
      title: "شرایط استفاده",
      intro: "این شرایط یک الگو است و پیش از راه‌اندازی باید توسط مشاور حقوقی بررسی شود.",
      sections: [
        { heading: "استفاده از سرویس", body: ["شما می‌توانید از PATRIK VPN برای مقاصد قانونی استفاده کنید و مجاز به حمله به سامانه‌ها، ارسال هرزنامه یا نقض حقوق دیگران نیستید."] },
        { heading: "حساب‌ها", body: ["حفظ امنیت اطلاعات ورود بر عهدهٔ شماست. ممکن است حساب‌هایی را که از سرویس سوءاستفاده کنند تعلیق کنیم."] },
        { heading: "اشتراک‌ها", body: ["طرح‌های پولی تا زمان لغو تمدید می‌شوند. لغو در پایان دورهٔ جاری اعمال می‌شود."] },
        { heading: "عدم ضمانت", body: ["سرویس همان‌گونه که هست ارائه می‌شود و دسترس‌پذیری سرورهای مشخص تضمین نمی‌شود."] },
      ],
    },
    privacyPolicy: {
      title: "سیاست حفظ حریم خصوصی",
      intro: "این سیاست یک الگوی منطبق با رفتار واقعی سامانه است و پیش از راه‌اندازی باید توسط مشاور حقوقی بررسی شود.",
      sections: [
        { heading: "مسئول داده", body: ["گردانندهٔ این استقرار. اطلاعات تماس در صفحهٔ تماس آمده است."] },
        { heading: "داده‌هایی که پردازش می‌کنیم", bullets: ["حساب: ایمیل، درهم‌سازی گذرواژه، نام نمایشی اختیاری، زبان و منطقهٔ زمانی", "دستگاه‌ها: نام، سیستم‌عامل، کلید عمومی WireGuard، نسخهٔ برنامه و آخرین فعالیت", "امنیت: سوابق نشست و رویدادهای امنیتی با پیشوند کلی IP (‎/24 و ‎/48)", "صورتحساب: طرح، وضعیت اشتراک و فاکتورها (اطلاعات کارت نزد ارائه‌دهندهٔ پرداخت است)", "مصرف: مجموع ماهانهٔ بایت هر حساب و تاریخچهٔ اختیاری ۳۰ روزهٔ اتصال"] },
        { heading: "مدت نگه‌داری", bullets: ["تاریخچهٔ اتصال: ۳۰ روز", "رویدادهای امنیتی: ۹۰ روز", "گزارش ممیزی مدیریتی: ۱ سال", "حساب‌های حذف‌شده بی‌درنگ ناشناس می‌شوند و فاکتورها طبق قانون نگه‌داری می‌شوند"] },
        { heading: "حقوق شما", body: ["داده‌های خود را از داشبورد دریافت یا حذف کنید یا با ما تماس بگیرید."] },
      ],
    },
    contact: {
      title: "تماس",
      intro: "مشتریان می‌توانند از داشبورد درخواست پشتیبانی ثبت کنند. برای گزارش‌های امنیتی SECURITY.md را ببینید.",
      sections: [{ heading: "پشتیبانی", body: ["کاربرانی که وارد شده‌اند سریع‌ترین پاسخ را از طریق درخواست پشتیبانی در داشبورد دریافت می‌کنند."] }],
    },
  },
};

export function siteCopy(locale: Locale): SiteCopy {
  return locale === "fa" ? fa : en;
}
