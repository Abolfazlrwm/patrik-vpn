"""Downloads a self-contained Android build toolchain into .toolchains/ (gitignored):
Microsoft Build of OpenJDK 21, Android command-line tools and Gradle. Nothing is
installed system-wide. Archives are verified against the publishers' checksums
where they are published (Gradle .sha256, Android repository SHA-1)."""
import hashlib
import io
import json
import re
import sys
import urllib.request
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
TC = ROOT / ".toolchains"
UA = {"User-Agent": "patrik-vpn-build"}


def fetch(url: str) -> bytes:
    return urllib.request.urlopen(urllib.request.Request(url, headers=UA), timeout=900).read()


def unzip(data: bytes, dest: Path) -> None:
    dest.mkdir(parents=True, exist_ok=True)
    zipfile.ZipFile(io.BytesIO(data)).extractall(dest)


def main() -> None:
    TC.mkdir(exist_ok=True)
    # JDK
    if not any((TC / "jdk").glob("*/bin/java.exe")):
        jdk = fetch("https://aka.ms/download-jdk/microsoft-jdk-21-windows-x64.zip")
        sha = fetch("https://aka.ms/download-jdk/microsoft-jdk-21-windows-x64.zip.sha256sum.txt").decode().split()[0].lower()
        if hashlib.sha256(jdk).hexdigest() != sha:
            sys.exit("JDK checksum mismatch")
        unzip(jdk, TC / "jdk")
        print("jdk ok", sha)
    # Android command-line tools
    repo = fetch("https://dl.google.com/android/repository/repository2-3.xml").decode()
    build = max(re.findall(r"commandlinetools-win-(\d+)_latest\.zip", repo), key=int)
    name = f"commandlinetools-win-{build}_latest.zip"
    m = re.search(r"<checksum type=\"sha1\">([0-9a-f]{40})</checksum>\s*<url>" + re.escape(name), repo)
    sdk = TC / "android-sdk"
    if not (sdk / "cmdline-tools" / "latest" / "bin" / "sdkmanager.bat").exists():
        data = fetch("https://dl.google.com/android/repository/" + name)
        if m and hashlib.sha1(data).hexdigest() != m.group(1):
            sys.exit("cmdline-tools checksum mismatch")
        tmp = sdk / "_tmp"
        unzip(data, tmp)
        (sdk / "cmdline-tools").mkdir(parents=True, exist_ok=True)
        (tmp / "cmdline-tools").rename(sdk / "cmdline-tools" / "latest")
        tmp.rmdir()
        print("cmdline-tools ok", build, "sha1 verified" if m else "no published sha1")
    # Gradle
    ver = json.loads(fetch("https://services.gradle.org/versions/current"))["version"]
    gdir = TC / "gradle"
    if not (gdir / f"gradle-{ver}" / "bin" / "gradle.bat").exists():
        url = f"https://services.gradle.org/distributions/gradle-{ver}-bin.zip"
        data = fetch(url)
        sha = fetch(url + ".sha256").decode().strip()
        if hashlib.sha256(data).hexdigest() != sha:
            sys.exit("gradle checksum mismatch")
        unzip(data, gdir)
        print("gradle ok", ver)
    print("done")


if __name__ == "__main__":
    main()
