# cups-autosetup 集成（可选，默认不运行）

`cups-autosetup` 是打印机自动发现 + 驱动分级匹配脚本：设备一出现（USB 热插 / DNS-SD 广播 / 厂商 backend 枚举），按 **专用 PPD → 免驱 → 通用兜底** 的顺序决定用什么驱动并自动建队列，只新建、不删不改你已有的队列。

本目录是它的 v1.9 副本，**只作文件分发**：

| 保证 | 做法 |
|---|---|
| 镜像里不装成系统命令 | `Dockerfile` 只是 `COPY integrations/cups-autosetup/ /opt/cups-autosetup/`，不装进 `/usr/local/sbin` |
| 容器启动不自动跑 | `entrypoint.sh` 里那段被 `CUPS_AUTOSETUP=1` 守着，默认 `0` 时整段跳过 |
| 不注册任何服务 | 不写 systemd unit / supervisor conf / cron，除非你手工执行 `install.sh` |

## 启用（容器内）

```sh
docker run ... -e CUPS_AUTOSETUP=1 ...
```

或 compose 里：

```yaml
services:
  cups:
    environment:
      CUPS_AUTOSETUP: "1"
```

容器启动时 `entrypoint.sh` 会：

1. 把 `/opt/cups-autosetup/cups-autosetup.sh` 装到 `/usr/local/sbin/`；
2. 首次启动时把 `cups-autosetup.conf` 放到 `/etc/cups-autosetup.conf`（已存在则不覆盖，重启保留你的改动）；
3. 以 `--event` 常驻：USB 拓扑一变立刻跑一轮，网络设备每 60 秒兜底全扫（日志 `/var/log/cups-autosetup.log`）。

想关掉就删掉这个环境变量或设成 `0`，重启容器即可（已建的队列会保留，脚本不再跑）。

## 启用（真机 / 容器里手工）

```sh
cd /opt/cups-autosetup
sh install.sh              # 自动判断 systemd / supervisord / cron 并托管
sh install.sh --status     # 看装在哪、进程在不在
sh install.sh --uninstall  # 停服务、移除服务定义（队列/状态/配置都留着）
```

## 常用命令

```sh
cups-autosetup.sh --dry-run        # 只看决策，不建队列
cups-autosetup.sh --once           # 真跑一轮
cups-autosetup.sh --status         # 看处理记录
cups-autosetup.sh --upgrade-ppd    # 老队列能不能换后来才装上的专用 PPD（只看）
cups-autosetup.sh --pinned         # 哪些队列被冻结、每条队列当前的 PPD 基线
cups-autosetup.sh --usb-id         # 每台 USB 设备拿到的 1284 device ID 及来源
cups-autosetup.sh --vendor-view    # 厂商 backend 枚举出来的设备与型号
```

## 注意

- **会自动建队列**：启用后新发现的设备会被建成 `AUTO-<型号>-<hash>`（前缀见 `QUEUE_PREFIX`）。不想要前缀就改配置。
- **会自动换 PPD**：显式设置 `AUTO_UPGRADE_PPD=1`（默认关闭）时，PPD 库出现新文件后，原本用免驱/通用兜底的队列会换成新装的专用 PPD（旧 PPD 备份在 `/var/lib/cups-autosetup/ppd-backup/`）。不想要就设 `0`。
- **容器权限**：USB 打印机需要宿主把 `/dev/bus/usb` 挂进来；网络打印机只需容器能访问对应网段。容器内一般没有 `systemd-udevd`，所以 USB 触发靠 `/sys`、`/dev/bus/usb` 的拓扑比对，不是 udev 事件。
- **手动改过的驱动不会被覆盖**（`AUTO_FREEZE_MANUAL=1`，v1.9 起）：脚本每次写 PPD 都记下 md5 基线，之后发现某条队列的 PPD 被人换过，就把它冻结进 `/var/lib/cups-autosetup/pinned.tsv` 并永不再动（`--force` 也不动）；要交回脚本管用 `--unpin <队列>`。有创建记录但缺少基线的队列首次只"接管现状"记基线，那一轮不动。
- **不碰局域网 CUPS 分享出来的队列**（`EXCLUDE_CUPS_SHARED=1`），也不会动别人手工配的打印机，即使加上 `--force` 也要求队列名和设备 URI 均匹配脚本的创建记录。

## 上游

完整文档（决策链、打分表、三道去重闸、USB 1284 ID 分层、排错表）见本目录 `README.md`；项目地址：<https://github.com/look0613415/cups-autosetup>（v1.9，MIT）。
