# 打印机驱动

AIO 和分体部署均可通过管理员网页或 CUPS 容器命令管理驱动。使用外部 CUPS 时，在打印服务器上安装驱动。支持 IPP Everywhere 的设备可先尝试免驱打印。

在 AIO 或分体部署中，管理员可以在「管理 → 打印机管理 → 添加打印机 → 添加 Windows 共享打印机」测试 SMB 连接、选择驱动并添加队列。见 [Windows 共享打印机教程](windows-shared-printer.md)。

## 队列管理

管理员打开「管理 → 打印机管理」。AIO 和分体部署请一起更新 Web 与 CUPS Agent。外接 CUPS 且未启用本地设备管理时，在打印服务器上维护队列。

- **打印机队列**分别显示 USB 检测结果、CUPS 队列状态、异常原因、未完成任务和是否接收新任务。刷新后以最新扫描结果为准。扫描失败显示未知，网络打印机不根据 USB 扫描判定离线。
- **管理队列**可查看任务、暂停或恢复打印、拒绝或接收新任务、设置 CUPS 默认队列、复制客户端 IPP 地址。复制前核对主机和端口，反向代理地址可能与 CUPS 不同。暂停仍可接收任务，拒绝新任务不会清空积压任务。
- **编辑配置**可改描述、位置、共享、驱动及无凭据的 `ipp`、`ipps`、`socket`、`lpd` 地址。先在「驱动管理」安装所需驱动，再搜索本机型号。更换驱动或地址会暂停队列。Raw 队列试打仅支持明确确认兼容 TSPL 的标签机，其他 Raw 设备请用厂商工具。
- **删除队列**需二次确认。先在「打印 → CUPS 任务」处理积压，在「定时任务」删除或改派引用该队列的计划，包括已停用计划。页面会显示关联的个人预置数量。删除会使客户端的原连接失效，预置使用者也需要重新选择打印机。仅需换口时请直接换绑。

### 更换 USB Hub

1. 将设备同时接好，点击「刷新状态」。在「USB 拓扑」按 Hub 路径核对插孔和队列名。旧插孔未检测到设备也可能是断电或拔线。
2. 单台选择「换绑端口」，多台选择「批量换绑」。候选设备必须具有相同的原始 USB URI。手动指定新插孔，不确定的项保持原样。批量换绑只能选择空闲端口。
   - 如需互换，确保两台设备均在线且各自独占一个端口。在其中一个队列的「管理队列 → 换绑端口」中选择「⇄ 与另一队列互换」，核对两个队列的端口和任务，点击「确认互换并暂停」。系统先暂停两个队列，再交换设备地址。写入失败时会尝试恢复原绑定，请核对两个端口再手动恢复打印。
3. 核对原端口、新端口和任务数量后确认。服务器逐项重新扫描并更新原队列的 DeviceURI，保留队列名、驱动、共享和客户端连接。批量操作逐项报告结果，失败不会撤销其他成功项。
4. 换绑后保持暂停。核实纸张和积压任务，再恢复打印并逐台试打。如果暂停后设备更新失败，队列也可能保持暂停，请刷新后核对。

### 备份与恢复

在「备份与恢复」导出 JSON，文件含设备地址、序列号、描述、位置、共享、默认队列标记和驱动型号，请妥善保管。文件不含驱动包、PPD 内容、打印任务、凭据或 Web 数据库。SMB、带认证信息或不支持的网络地址会隐藏，无法通过此文件重建。

选择不超过 1 MiB 的 JSON 先预览，再逐个确认恢复。同名队列默认保留当前驱动，新队列必须选择已安装的型号、Raw 或适用的 IPP Everywhere。核对 USB 插孔，必要时重新选择默认队列。恢复后检查接收状态并手动恢复打印。

## USB 端口绑定

使用本项目带端口补丁的 AIO 或分体 CUPS 镜像时，将所有打印机同时接入，在「管理 → 打印机管理 → 添加打印机」中扫描设备。外部 CUPS 需要相同的 USB 后端支持。没有端口信息时，网页不提供此选项。

- 单台设备默认沿用普通 USB 队列。需要固定插孔时，勾选「绑定 USB 端口」后添加。
- 多台设备的原始 USB URI 相同时，网页强制按端口添加。已有同一 URI 的端口队列时，即使只剩一台在线也保留此限制。建议按插孔命名队列并逐台试打。
- 旧队列不会自动迁移。使用「管理队列 → 换绑端口」把原队列绑定到指定插孔，避免相同设备串台。

例如，`usb://TSC/TTP-244?serial=000001&port=1-2.1` 指总线 1 的 2 号端口下的 Hub 第 1 个插孔。端口队列要求端口和设备 URI 同时匹配，目标离线时等待，不转发给其他插孔。交换相同设备后任务跟随插孔。重启或重插后若总线编号、Hub 接线或设备 URI 变化，请重新核对端口并换绑。原始 USB 地址变化时请先核实设备身份。此设置只影响打印，不改变扫描设备选择。

## 安装与卸载

列出可用驱动，将 `canon-ufr2` 换成匹配的驱动名。安装后在 CUPS 管理页添加队列并试打。

```sh
docker compose exec cups driver-list
docker compose exec cups driver-install canon-ufr2
docker compose exec cups driver-list --installed
```

卸载前先确认没有队列依赖该驱动，再运行 `docker compose exec cups driver-remove canon-ufr2`。

### Canon 喷墨：`canon-inkjet`

`canon-inkjet` 装佳能官方 IJ 喷墨驱动 `cnijfilter2` 6.90，一次带齐 **179 个机型 PPD**：PIXMA / MAXIFY 的 G（G1020–G7080）、GX、GM、TS、TR、MG、MB、E、XK、iB 系列。激光机型仍归 `canon-ufr2`（imageCLASS / i-SENSYS / imageRUNNER / MF / LBP）和 `canon-capt`（LBP2900），三方靠机型前缀区分，互不抢占。

```sh
docker compose exec cups driver-install canon-inkjet
docker compose exec cups lpinfo -m | grep -i 'canon-g'
```

- 只支持 **amd64 与 arm64**。佳能这个版本只发布 amd64 / arm64 / i386 / mips64el 四种 deb，没有 32 位 ARM 二进制，`armhf` 返回 3，请改走免驱（IPP Everywhere）。
- 包体会往 `/usr/lib` 放 4 个闭源库、往 `/usr/share/ppd` 放 179 个 PPD（由 postinst 软链进 `/usr/share/cups/model`），这些路径超出文件级快照白名单，所以脚本把官方 `.deb` 归档进 `packages/`，容器重建时由 `restore-drivers` 重新 `dpkg -i` 并重跑 postinst 才能完整恢复。
- 驱动在安装时从佳能官方 CDN（`gdlp01.c-wss.com`）现取，SHA-256 由脚本内置常量校验。它**不能**像 `escpr` 那样把包上传到本仓库的 `cups-driver` Release 做镜像：包内含闭源二进制，Canon EULA 第 2 条禁止再分发。升级版本时同步改脚本配置段的 `CANON_IJ_URL` 与 `CANON_IJ_SHA256`。

### ARM64 上的 Epson 喷墨打印机

Epson 国行驱动包（`epson-cn`）仅支持 amd64。使用 AIO 或分体部署时，先在内置的 ESC/P-R 驱动中查找型号，例如 L805、L455。使用 L14150、L8050 等机型时，在「管理 → 打印机管理 → 驱动管理」安装 **Epson ESC/P-R 2**（`escpr2`），再添加队列并选择对应型号。

amd64、arm64 和 armhf 均使用预编译的 Debian 包。安装脚本校验 SHA256 后归档原包，供容器重建时恢复，无需在设备上编译。

### Epson ESC/P-R 一代升级到 1.8.10：`escpr`

镜像自带的 `printer-driver-escpr` 是 Debian trixie 的 1.7.8（568 个 PPD）。需要更新的机型时安装 `escpr`，换成 622 个 PPD，多出 54 个（PX-M731F、EW-M531F、WF-3920/4920/4930/5930、EP-889A 等）。

```sh
docker compose exec cups driver-install escpr
docker compose exec cups driver-list --installed
```

- 只支持 **glibc ≥ 2.38** 的镜像（trixie 2.41、Ubuntu 24.04 可用；bookworm 2.36、22.04 2.35 返回 3），其余环境继续用自带的 1.7.8。
- 一代 filter 的 RUNPATH 与 wrapper 的 filter 路径都写死在 Debian 包的位置上，所以脚本先 purge 镜像自带的 `printer-driver-escpr` 再原地接管这批文件；卸载时 `remove-escpr.sh` 会把 apt 包装回来。
- 驱动采用 GPL-2.0 协议。三个架构的驱动包和[对应源码](https://github.com/hanxi/cups-web/releases/download/cups-driver/epson-inkjet-printer-escpr_1.8.10.orig.tar.gz)均发布在本仓库的 `cups-driver` Release 中，许可证正文见 [LICENSES/GPL-2.0.txt](../LICENSES/GPL-2.0.txt)。

### Lenovo M7650DNF

在 amd64 或 arm64 上，从「管理 → 打印机管理 → 驱动管理」安装 **Lenovo M7650DNF**，或执行以下命令。预编译的 Debian 包包含[专用打印和扫描驱动](https://github.com/lalasou/Lenovo-M7650DNF-driver)，保留系统的 brlaser 和 SANE。

```sh
docker compose exec cups driver-install m7650dnf
```

1. 在 CUPS 中添加网络打印队列，选择 **Lenovo M7650DNF** 专用 PPD。设备地址可填 `socket://192.168.1.50:9100`，将示例 IP 换成一体机的实际地址。也支持 `ipp`、`ipps` 和 `lpd`。
2. 在网页「扫描」中点击「刷新设备」。CUPS Agent 从使用专用 PPD 的队列中提取 IP，同一 IP 只列一次。请确保容器能访问一体机的 TCP 54921 端口。
3. 平板可扫描为 PNG、JPEG 或 PDF。选择 PDF 后可开启「逐页确认」。自动送稿器（ADF）仅支持 PDF，每次最多 30 页。

如果用 USB 打印、通过网络扫描，或要补充其他设备，可在 Compose 的 `.env` 中设置 `M7650DNF_SCAN_HOSTS=192.168.1.50,192.168.1.51`，多个 IP 用英文逗号分隔。重建运行 CUPS Agent 的 AIO 或 CUPS 容器后刷新设备。

## 持久化

默认挂载 `.drivers` 到 `/opt/cups-drivers/data`。重建容器时保留该目录和 `.etc`。启动时 `restore-drivers` 按以下顺序恢复每个驱动。

1. 按 `packages.txt` 用 `dpkg -i` 安装 `packages/` 中归档的 `.deb`。
2. 按 `manifest.txt` 恢复源码编译文件、固件、PPD 和符号链接。

## 网页管理

AIO 自带 CUPS Agent。分体 Compose 在两个服务中设置 `CUPS_AGENT=1`，升级时需同步更新两个镜像和 Compose 文件。Web 校验管理员权限后，通过 `/run/cups-agent/agent.sock` 将驱动请求转发到 CUPS 容器。访问此套接字可用 root 权限安装软件包，请勿将专用卷共享给其他服务。外接 CUPS 时保持 Agent 关闭，在打印服务器上安装驱动。

管理员可上传 `.ppd` 或 `.deb`，请求上限为 64 MiB。安装 `.deb` 会运行包内脚本，只使用可信来源。

安装、卸载和一键设置共用一个异步任务。查看实时日志，任务完成后再提交下一项。一键设置需要匹配的 PPD 或 `everywhere`。

## 单文件部署

单文件二进制（release 产物）不包含驱动安装脚本，也不包含 `driver-install` / `driver-remove` 命令，它们只随容器镜像分发。`/api/admin/drivers` 随列表一起返回 `capabilities`，网页按能力渲染整块区域，而不是逐行禁用按钮：

- `install` 为 `false`：不显示驱动表格，改为一条说明和两条出路。
- `uploadDeb` 为 `false`：上传控件只接受 `.ppd`。安装 `.deb` 会以 root 在宿主机执行包内脚本，默认关闭；确实需要时设 `CUPS_DRIVER_HOST_INSTALL=1` 放行，接口会返回一条警告，说明该包不受驱动快照管理。
- `cupsClient` 为 `false`（本机缺少 `lpinfo` 或 `lpadmin`）：检测卡片给出提示。`detect` 只看 `lpinfo`，两者分开判断：缺 `lpinfo` 时检测与 PPD 候选接口返回 503，缺 `lpadmin` 时建队列接口返回 503。

两条出路：

1. 改用容器镜像部署（`docker-compose.yml`），得到完整的一键安装、卸载与 `.deb` 归档恢复。
2. 单文件 Web 连接容器里的 CUPS Agent：release 提供 `cups-web-agent-<suffix>`（`-tags cups_agent,minimal_fonts`，仅 Linux）。在带 CUPS 与驱动脚本的容器里启动它，Web 侧设置 `CUPS_AGENT=1` 和 `CUPS_WEB_DEPLOYMENT=docker-web`，并让两侧的 `CUPS_AGENT_SOCKET` 指向同一个 socket。socket 默认 `0600`，跨用户访问时用 `CUPS_AGENT_SOCKET_MODE` 放宽——能访问该 socket 的进程等同于拥有 root 级驱动管理能力。socket 所在目录对 other 不得有写或执行权限（group 共享可用 `0750` 目录 + `0660` socket），否则 agent 拒绝启动——目录权限同时挡住了抢注同名 socket 与权限收紧前的连接窗口。agent 的 `/v1/capabilities` 仍上报 `protocol: 1`（旧 Web 只接受 1，升版会让「旧 Web + 新 agent」掉能力），驱动页能力由 agent 侧的 `/api/admin/drivers` 直接给出。

## 驱动脚本约定

- 用 `dpkg --print-architecture` 探测架构。安装成功返回 `0`，架构不支持返回 `3`。
- 安装、卸载和恢复都要检查路径白名单和镜像包归属，保护镜像自带的 CUPS 文件。处理符号链接时保留链接本身。
- 编译脚本只注册一次 `EXIT` 清理。`capture-debs` 和 `restore-drivers` 记录错误并返回 `0`，避免中断 apt 或阻止 CUPS 启动。
- 驱动可以在 `scripts/driver/remove-<name>.sh` 放卸载兜底钩子。`driver-remove` 在 purge 包并按 `manifest.txt` 删除之后调用它，钩子失败只告警，不影响卸载结果。

## 驱动包下载与校验

从 GitHub 下载资产的脚本（驱动安装脚本 `scripts/driver/install-*.sh`，以及镜像构建期编译 CUPS 的 `scripts/build/install-cups.sh`）统一 source `scripts/driver/github-download.sh`，用 `github_download <url> <目标文件> <sha256>` 代替裸 `curl` / `wget`：

- 候选地址按 `GITHUB_PROXY` → 内置公共镜像 → GitHub 上游的顺序尝试，每个地址只试一次，低速或失败立刻换下一个。厂商 CDN（Canon UFR II、foo2zjs 固件源等）不加镜像前缀。镜像清单集中在 `scripts/driver/github-download.sh` 的 `GITHUB_MIRROR_PREFIXES` 与 `cmd/server/github_mirror.go` 的 `githubMirrorPrefixes`，新增或下线镜像要同时改这两处，`cmd/server/github_mirror_test.go` 会校验两边一致。
- **SHA-256 是必填参数**：镜像站不是我们的基础设施，而下载物会被 `dpkg -i` 安装或被 `gcc` 编译后以 root 执行。哈希不匹配就换下一个地址，全部失败则脚本非零退出，不会留下半截文件。
- 升级驱动版本时必须同步更新脚本配置段的 SHA-256 常量，否则安装会直接失败。第三方仓库的源码（`Canon-LBP2900B`、`foo2zjs`）已固定到具体 commit，避免上游分支漂移导致哈希失效。
- `GITHUB_PROXY` 形如 `https://mirror.example.com`（拼在原始地址之前），设为 `off` / `direct` / `none` 时只走 GitHub 上游。容器部署时写进 `.env`，`driver-install` 会把它透传给安装脚本；镜像构建期用 `docker build --build-arg GITHUB_PROXY=https://mirror.example.com` 传入，不传则用内置公共镜像。

## 京瓷 ECOSYS M1025d：`kyocera-m1025d`

`kyocera-m1025d` 给京瓷 GDI / host-based 一体机装驱动：**amd64 装打印 + 扫描，arm64 只装打印**（armhf 等 32 位架构明确不支持，脚本 `exit 3` 并提示改用 IPP 共享）。

```sh
docker compose exec cups driver-install kyocera-m1025d
docker compose exec cups lpinfo -m | grep -i kyocera   # 确认 PPD 已就位
```

**本仓库不托管任何京瓷二进制。** 京瓷的驱动包受 "All Rights Reserved / 未经书面许可不得复制、修改、再分发" 约束，放进 release 属于违规再分发。安装时改为从京瓷官方渠道下载，并双向校验（外层容器 sha256 + 内层文件 md5）：

| 组件 | 官方来源 | 校验 |
| --- | --- | --- |
| 打印驱动 deb（filter + 11 份 PPD） | 京瓷中国站「国产系统打印驱动」阿里云 OSS 直链，512 KB | sha256 `71b5b199…` |
| 扫描驱动 | 京瓷欧洲站下载中心 `SANE_Driver_zip.download.zip`，32 MB | ZIP sha256 `3076b7ae…` + 内层 deb md5 `6bf1b5f3…` |

官方包一更新，校验立刻失败并提示去官网复核，不会静默装到陌生二进制。用户点安装即表示接受京瓷随包的许可条款（官方下载页有 "Terms to accept before downloading"）；脚本只做搬运与解包，**不修改任何厂商文件的内容**。

为什么必须用京瓷自家的 filter：M1025d 属于 GDI 家族（FS-1020MFP / FS-1025MFP / FS-1040 / FS-1060DN / FS-1120MFP / FS-1125MFP / P1025 / P1025d / M1520h / M1025 / M1025d），机器既没有 PCL 也没有 PostScript，`pxlmono` / `pcl6` / Gutenprint / foomatic / IPP Everywhere / AirPrint 全部不出图。只有京瓷的 `rastertokpsl` 能把 CUPS raster 转成 KPSL 数据流（输出以魔数 `LSPK` 开头）。

安装内容：

- `rastertokpsl` → `/usr/lib/cups/filter/rastertokpsl`（PPD 的 `*cupsFilter` 写死这个绝对路径）
- 官方 deb 里的全部 11 份 PPD → `/usr/share/cups/model/kyocera/`（主用 `Kyocera ECOSYS M1025dGDI.ppd`，`*1284DeviceID` 为 `MDL:ECOSYS M1025d`；同族机型共用同一 filter）
- **仅 amd64**：官方 `kyocera-sane_2.2.1511_amd64.deb` **原样** `dpkg -i`，提供 SANE 扫描
- **仅 arm64**：`qemu-x86_64-static` + 34 个文件的最小 amd64 sysroot → `/usr/lib/cups/kyocera-m1025d/`，filter 变成一层 `exec` wrapper

厂商只发布 x86-64 二进制。arm64 靠 qemu-user 模拟执行打印侧，已实测（Ubuntu 20.04 aarch64 / CUPS 2.3.1）：安装自检通过，真实 rasters 输入输出 3212 字节、文件头 `LSPK`。arm64 运行时是 release 里唯一的二进制资产，**全部为自由软件**（qemu GPL-2.0、glibc 等 LGPL-2.1+、libcups Apache-2.0、若干 MIT/BSD），包内附 `LICENSES/` 全文与 `SOURCES.txt`（逐库来源包 + 源码获取途径），因此再分发合规。

扫描侧必须在 amd64 上做，原因是架构而不是权限：`libsane-kyocera.so.1.3.1` 是 x86-64 共享库，SANE 后端由 `libsane` 进程 `dlopen` 进来，qemu-user 只能模拟**独立可执行文件**，无法把一个异架构 `.so` 装进 aarch64 进程。所以 arm64 上脚本跳过扫描组件，并在输出里说明。

扫描部分的三处实现细节（都是踩过的坑）：

- **厂商后端不做任何修补**：`kyocera-sane` 自带的 `libsane-kyocera.so.1.3.1`（md5 `9e9517c0…`）在部分发行版上（Debian 13 + sane-backends 1.2.1）接入 USB 设备 `0482:06ce` 时 `scanimage -L` 会段错误（rc=139）。网上流传的"修好的后端"经逐字节比对是**同一份厂商二进制改了 2 个字节**（文件偏移 133489/133490，build-id 仍相同），属篡改，违反京瓷条款，本驱动不采用、也不再分发。扫描是否可用取决于发行版与固件，打印不受影响。
- **`/etc/sane.d/dll.conf` 装前留底、卸后还原**：厂商 postinst 会 `sed -i` / `echo >>` 这个文件，而它属于镜像自带的 `libsane-common`。原样安装厂商 deb（不改其内容）后，把 dll.conf 备份到 `/usr/lib/cups/kyocera-m1025d/dll.conf.bak`（白名单内），`remove-kyocera-m1025d.sh` 卸载时还原，避免 purge 后残留后端行或被文件级快照连带删除。
- **必须交官方原始 deb 给包级快照**：扫描产物（`/etc/sane.d`、`/usr/local/kyocera`、`/usr/lib/sane`）几乎全在文件级白名单外，只有 `DRIVER_PKG_DIR` 包级归档能把它们完整装回来。

两处实现细节值得记一笔，都是踩过的坑：

- **runtime 必须放在 `/usr/lib/cups/` 下**（不是 `/usr/local/lib`）。`driver-install` 的文件级快照按路径前缀白名单（`ALLOWED_PREFIXES`）采集产物，`/usr/local/lib` 不在其中——放错位置则 sysroot 不进 manifest，容器重建后 filter 变成找不到动态链接器的破 wrapper。
- **该目录必须 `chmod a+rX`**。CUPS filter 以 `lp` 用户运行，权限不足时 filter 立刻 `status 1`，`error_log` 只报 `Unable to open raster stream - : Broken pipe`——看起来像 ghostscript 坏了，实际是权限。

已知限制：`cupstestppd` 会报 8 条 `*UIConstraints` 引用了 PPD 里不存在的 `*InputSlot`。CUPS 运行时会忽略无效约束，不影响打印；PPD 许可要求内容不得改动，所以不做修补。`scanimage -A`（参数探测）会让京瓷后端段错误，cups-web 的扫描参数自动探测对它不可用，需要手填分辨率/模式。

持久化：PPD、filter 与 arm64 runtime 落在文件级快照白名单内；扫描部分靠包级归档（官方原始 `kyocera-sane_*.deb`）。容器重建由 `restore-drivers` 按 manifest + packages 恢复。
