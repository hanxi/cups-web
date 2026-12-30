#!/usr/bin/env python3
"""Build an offline fnOS package from an architecture-specific runtime tar."""
import argparse
import gzip
import hashlib
import io
import json
import os
import re
import shutil
import struct
import subprocess
import tarfile
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ARCH = {"amd64": ("x86", 62), "arm64": ("arm", 183)}
FNPACK = {
    "x86_64": ("amd64", "f1c8579c161b4dea79cbe193343a32a52b238a77312c73ade7672880408a0269"),
    "aarch64": ("arm", "443a8020576e415f753f1e9ef672ab168b00c9de8530f50d25fd8707797190ce"),
}
PORTS = {"cups": "631", "web": "1181", "aio": "1180"}


def field(kind, name, title, default=None, required=False):
    value = {"type": kind, "field": "wizard_" + name, "label": title}
    if default is not None:
        value["initValue"] = default
    if required:
        value["rules"] = [{"required": True, "message": title}]
    return value


def wizard(variant, install):
    port_label = "IPP 端口 / IPP port" if variant == "cups" else "Web 端口 / Web port"
    items = [field("text", "port", port_label, PORTS[variant], True)]
    if variant == "cups":
        sharing = field("radio", "share", "局域网 IPP 和 AirPrint / LAN IPP and AirPrint", "false")
        sharing["options"] = [{"label": "关闭 / Off", "value": "false"}, {"label": "启用 / On", "value": "true"}]
        items.append(sharing)
    elif variant == "aio":
        if install:
            items.append(field("password", "password", "admin 密码 / Administrator password (8–72 bytes)", required=True))
        sharing = field("radio", "share", "局域网 IPP 和 AirPrint / LAN IPP and AirPrint", "false")
        sharing["options"] = [{"label": "关闭 / Off", "value": "false"}, {"label": "启用 / On", "value": "true"}]
        items.append(sharing)
    else:
        if install:
            items.append(field("password", "password", "admin 密码 / Administrator password (8–72 bytes)", required=True))
        connection = field("select", "connection", "CUPS 连接方式 / CUPS connection", "tcp", True)
        connection["options"] = [{"label": "TCP", "value": "tcp"}, {"label": "Unix Socket", "value": "socket"}]
        items.extend([
            connection,
            field("text", "cups_host", "CUPS TCP 地址 / CUPS TCP address", f"localhost:{PORTS['cups']}"),
            field("text", "cups_socket", "CUPS Unix Socket 绝对路径 / Absolute socket path"),
        ])
    return [{"stepTitle": "CUPS" if variant == "cups" else "CUPS Web", "items": items}]


def uninstall_wizard():
    data = field("radio", "uninstall_data", "应用数据 / Application data", "keep")
    data["options"] = [
        {"label": "保留数据，重新安装后可恢复 / Keep data (restored on reinstall)", "value": "keep"},
        {"label": "删除数据，不可恢复 / Delete data (cannot be recovered)", "value": "delete"},
    ]
    return [{"stepTitle": "卸载 / Uninstall", "items": [
        data,
        {"type": "tips", "helpText": "数据保存在飞牛的应用数据目录内。选择保留时，重新安装应用会自动恢复全部内容；"
                                     "选择删除将清空本应用的全部数据（Web 配置与数据库、上传/扫描件、CUPS 队列与驱动等），不可恢复。"},
    ]}]


def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def validate_runtime(archive, variant, arch):
    with tarfile.open(archive) as tar:
        members = {m.name.removeprefix("./").rstrip("/"): m for m in tar}
        printing = {"usr/sbin/cupsd", "usr/sbin/lpadmin", "usr/bin/lpstat", "usr/sbin/ipp-usb",
                    "usr/sbin/avahi-daemon"}
        documents = {"ofd-converter.jar", "usr/bin/java", "usr/bin/libreoffice",
                     "usr/bin/soffice", "usr/lib/libreoffice/program/soffice.bin"}
        if variant == "cups":
            executable = "usr/sbin/cupsd"
            required = printing | {"usr/bin/dbus-daemon", "etc/cups/cupsd.conf", "usr/bin/gs"}
            forbidden = documents | {"cups-web"}
        elif variant == "aio":
            executable = "cups-web"
            required = printing | {
                "usr/bin/dbus-daemon", "etc/cups/cupsd.conf", "usr/bin/gs",
                executable, "usr/bin/fc-cache", "usr/bin/scanimage",
                "usr/lib/cups/backend/smb", "usr/local/bin/driver-install", "usr/local/bin/restore-drivers",
            }
            forbidden = documents
        else:
            executable = "cups-web"
            required = {executable, "usr/bin/fc-cache"}
            forbidden = printing | {"usr/bin/scanimage"}
            forbidden |= documents | {"usr/bin/gs"}
        required.add("var/lib/dpkg/status")
        missing = required - members.keys()
        unexpected = forbidden & members.keys()
        if missing or unexpected:
            raise ValueError(f"Invalid {variant} runtime: missing {sorted(missing)}, unexpected {sorted(unexpected)}")
        with tar.extractfile(members[executable]) as binary:
            header = binary.read(20)
        if (len(header) != 20 or header[:6] != b"\x7fELF\x02\x01"
                or struct.unpack("<H", header[18:20])[0] != ARCH[arch][1]):
            raise ValueError("runtime executable does not match FPK architecture")


def inject_driverless(runtime, dest):
    """Append a driverless wrapper to the runtime tar for fnOS.

    Inside the package's private mount namespace the .local hostname in
    ippfind's URI cannot be resolved, so `driverless cat` emits an empty PPD
    and adding IPP Everywhere network printers fails. The wrapper resolves
    the DNS-SD service to a numeric URI via avahi-browse first and falls
    back to the original binary (kept as driverless.real). Appending tar
    members keeps every original byte as a prefix; the later member wins on
    extraction. Only the fnOS package is patched - Docker images are not.
    """
    wrapper = (HERE / "driverless-wrapper.sh").read_bytes()
    target = "usr/lib/cups/driver/driverless"
    with tarfile.open(runtime) as tar:
        members = tar.getmembers()
        names = [m.name.removeprefix("./") for m in members]
        if names.count(target) != 1:
            raise ValueError("runtime must contain exactly one driverless binary")
        if target + ".real" in names:
            raise ValueError("driverless is already wrapped")
        original = tar.extractfile(members[names.index(target)]).read()
        last = members[-1]
        end = (last.offset_data + last.size + 511) // 512 * 512
    add = io.BytesIO()
    with tarfile.open(fileobj=add, mode="w") as out:
        for name, content in ((target + ".real", original), (target, wrapper)):
            info = tarfile.TarInfo(name)
            info.size = len(content)
            info.mode = 0o755
            info.uid = info.gid = 0
            info.uname = info.gname = "root"
            info.mtime = 0
            out.addfile(info, io.BytesIO(content))
    with runtime.open("rb") as src, dest.open("wb") as dst:
        remaining = end
        while remaining:
            chunk = src.read(min(1024 * 1024, remaining))
            if not chunk:
                raise ValueError("runtime archive truncated")
            dst.write(chunk)
            remaining -= len(chunk)
        dst.write(add.getvalue())


def build(args):
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", args.version):
        raise ValueError("FPK version must be numeric X.Y.Z")
    validate_runtime(args.runtime, args.variant, args.arch)
    name = f"cups-web-{args.variant}"
    has_web = args.variant in ("web", "aio")
    with tempfile.TemporaryDirectory(prefix="fnos-") as work:
        work = Path(work)
        stage = work / name
        app = stage / "app"
        for path in ("app", "cmd", "config", "wizard"):
            (stage / path).mkdir(parents=True)
        (app / "variant").write_text(args.variant + "\n")
        files = ("inside",) if args.variant == "web" else ("inside", "usb-access.py", "cups-files.conf", "cupsd.conf", "cups-sharing.conf")
        for name_in in files:
            shutil.copy2(HERE / name_in, app / name_in)
        shutil.copy2(HERE / "service", stage / "cmd" / "service")
        # fnOS invokes lifecycle files from its own cmd directory.
        for hook, action in {
            "main": '"$@"', "install_callback": "install", "config_init": "validate",
            "config_callback": "configure", "upgrade_init": "stop", "upgrade_callback": "upgrade",
            "uninstall_init": "stop",
        }.items():
            path = stage / "cmd" / hook
            path.write_text(f'#!/bin/bash\nexec "$(dirname "$0")/service" {action}\n')
            path.chmod(0o755)
        path = stage / "cmd" / "install_init"
        path.write_text("#!/bin/bash\nexit 0\n")
        path.chmod(0o755)
        shutil.copy2(HERE / "uninstall-callback", stage / "cmd" / "uninstall_callback")
        (stage / "cmd" / "uninstall_callback").chmod(0o755)
        # Compress only once in a standalone member, so fnOS can stream extraction
        # and the release asset stays small even with a large executable tree.
        runtime_src = args.runtime
        if args.variant in ("cups", "aio"):
            runtime_src = work / "runtime-wrapped.tar"
            inject_driverless(args.runtime, runtime_src)
        with runtime_src.open("rb") as src, gzip.open(app / "runtime.tar", "wb", compresslevel=2) as dst:
            shutil.copyfileobj(src, dst, 1024 * 1024)
        command = f"{name}.Application"
        manifest = {
            "appname": name, "version": args.version, "platform": ARCH[args.arch][0],
            "display_name": "CUPS Print Server" if args.variant == "cups" else ("CUPS Web AIO" if args.variant == "aio" else "CUPS Web"), "source": "thirdparty",
            "maintainer": "hanxi", "maintainer_url": "https://github.com/hanxi/cups-web",
            "desc": "打印服务 / IPP print server" if args.variant == "cups" else "网页打印管理 / Browser-based print management",
            "os_min_version": "1.2.1200", "ctl_stop": "true",
            "service_port": "${wizard_port}", "disable_authorization_path": "true",
        }
        if has_web:
            manifest.update(desktop_uidir="ui", desktop_applaunchname=command)
        (stage / "manifest").write_text("".join(f"{key}={value}\n" for key, value in manifest.items()))
        write_json(stage / "config/privilege", {"defaults": {"run-as": "root"}, "username": name, "groupname": name})
        write_json(stage / "config/resource", {"data-share": {"shares": []}})
        if has_web:
            (app / "ui/images").mkdir(parents=True)
            write_json(app / "ui/config", {".url": {command: {
                "title": manifest["display_name"], "type": "url", "protocol": "http", "url": "/",
                "port": "${wizard_port}", "icon": "images/icon_{0}.png", "allUsers": False,
            }}})
        write_json(stage / "wizard/install", wizard(args.variant, True))
        write_json(stage / "wizard/config", wizard(args.variant, False))
        write_json(stage / "wizard/uninstall", uninstall_wizard())
        for size, icon in [(64, "ICON.PNG"), (256, "ICON_256.PNG")]:
            subprocess.run(["convert", HERE.parents[1] / "website/logo.png", "-resize",
                            f"{size}x{size}", "-background", "none", "-gravity", "center",
                            "-extent", f"{size}x{size}", stage / icon], check=True)
            if has_web:
                shutil.copyfile(stage / icon, app / f"ui/images/icon_{size}.png")
        fnpack = args.fnpack
        if fnpack is None:
            host, digest = FNPACK[os.uname().machine]
            fnpack = work / "fnpack"
            subprocess.run(["curl", "-fsSL", "--retry", "3", "--max-time", "120",
                            f"https://static2.fnnas.com/fnpack/fnpack-1.3.4-linux-{host}",
                            "-o", fnpack], check=True)
            if hashlib.sha256(fnpack.read_bytes()).hexdigest() != digest:
                raise ValueError("fnpack checksum mismatch")
            fnpack.chmod(0o755)
        subprocess.run([fnpack.resolve(), "build", "--nosign"], cwd=stage, check=True)
        package = stage / f"{name}.fpk"
        args.output.mkdir(parents=True, exist_ok=True)
        path = args.output / f"cups-web-fnos-{args.variant}-{args.arch}.fpk"
        shutil.copyfile(package, path)
        print(path)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--variant", choices=PORTS, required=True)
    parser.add_argument("--arch", choices=ARCH, required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--runtime", type=Path, required=True, help="tar exported from the matching Dockerfile target")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--fnpack", type=Path, help="use an already verified fnpack binary")
    build(parser.parse_args())
