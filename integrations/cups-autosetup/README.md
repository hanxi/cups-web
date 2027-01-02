# cups-autosetup

CUPS 打印机自动发现 + 驱动分级匹配。设备一接入（USB 热插、网络 DNS-SD 广播、或手工指定 URI），脚本按 **专用 PPD → 免驱 → 通用兜底** 的顺序决定用什么驱动，并自动建队列。

装的时候不用管本机是 systemd 还是容器里的 supervisord——`./install.sh` 自己判断（见[安装](#安装)）。

## 四种触发方式：一个幂等核心 + 四个薄入口

主体只有一套决策逻辑（`run_once`，重复执行无副作用），四种触发方式都只是"什么时候叫它跑一轮"，互不冲突——单实例锁保证同一时刻只有一个在跑。

| 触发 | 怎么用 | 适用场景 |
|---|---|---|
| **① 自动（常驻）** | `install.sh` 交给 systemd / supervisord / cron 托管，默认 `--event` | 装好就不用管，机器一直在守 |
| **② 事件（USB 热插）** | 同一个 `--event` 进程，每 `EVENT_INTERVAL`（默认 3s）比对一次 USB 拓扑指纹（`/sys/class/usbmisc`、`/sys/bus/usb/devices`、`/dev/bus/usb`），一变立刻跑一轮 | 插上就建，不用等轮询 |
| **③ 手动命令** | `cups-autosetup.sh --once` / `--dry-run` | 排错、验证、批量补建 |
| **④ 网页按钮** | 从 `cups-web` 之类的面板调 `cups-autosetup.sh --once`（一行 shell） | 不想 SSH 时点一下 |

事件模式为什么不是纯事件、还要留轮询：CUPS 自己不发"设备插入"事件（`cupsd` 只在启动时枚举 backend），网络打印机（DNS-SD/mDNS）也压根没有对应 event。所以 `--event` 做的是**事件优先 + 兜底轮询**：USB 拓扑一变立刻跑，网络侧每 `WATCH_INTERVAL`（默认 60s）全扫一次。一次全扫约 0.5–2 秒，常态开销可忽略（实测常驻进程 CPU 0.0%、RSS ≈ 1.4 MB）。

```sh
cups-autosetup.sh --event            # 常驻：USB 变动即触发 + 60s 兜底全扫（服务用的就是这个）
EVENT_INTERVAL=1 cups-autosetup.sh --event   # 想更灵敏
```

**容器里的限制**：容器内通常没有 `systemd-udevd` 也没有 `/run/udev`（170 实测如此），所以真正的 `udev` 规则收不到事件。想在**宿主**上拿到秒级 udev 触发，得在宿主写规则再 `docker exec` 进容器：

```
# 宿主 /etc/udev/rules.d/99-cups-autosetup.rules（按你的容器名改）
ACTION=="add", SUBSYSTEM=="usb", RUN+="/usr/bin/docker exec <容器名> /usr/local/sbin/cups-autosetup.sh --once"
```

这条规则比容器内 `EVENT_INTERVAL=3` 更快（毫秒级），但需要宿主 root 权限，且换容器名就得改。容器内事件模式是不动宿主就能用的最灵敏方案。

**网页前端不建议写进这个脚本**：它会以 root 跑、能任意建删队列，自己再起个 HTTP 端口等于多开一个攻击面。正确做法是在 `cups-web` 面板里加个按钮，点击执行 `cups-autosetup.sh --once`（或 `--dry-run` 先预览），权限与审计沿用面板那套。

## 为什么还需要轮询兜底

USB 有 `--event` 盯着，网络设备没有事件源，只能靠 `lpinfo -l -v` 定期全扫（`WATCH_INTERVAL`，默认 60 秒）。这也顺带兜住"USB 指纹采样漏掉"的极端情况——最坏晚 60 秒，不会永久漏。

## 决策链

每一轮对**新出现**的设备（URI 没有处理记录、也没有其它队列占用）依次判定：

| 顺序 | 判定 | 依据 | 输出 |
|---|---|---|---|
| 0 | 人工规则 | `/etc/cups-autosetup.rules` 里的正则命中 | 直接指定 PPD/`drv:///` 模型 |
| 1 | **专用 PPD** | 设备 `device-id` 的 `MFG`/`MDL` 与 PPD 库里的 `*1284DeviceID`/`*ModelName`/`*NickName` 比对打分 ≥ `MIN_SCORE` | 该 PPD 全路径 |
| 1b | **厂商断言** | 厂商 backend（`cnijbe2` 等）报出的型号，在 PPD 索引里精确命中 `*ModelName`/`MDL`（视同 95 分） | 该 PPD 全路径 |
| 2 | **免驱** | URI 是 `ipp://`/`ipps://`/`dnssd://`，且 `lpadmin -p … -m everywhere` 成功 | `everywhere`（CUPS 现场生成 PPD） |
| 3 | **通用兜底** | 按 `device-id` 的 `CMD` 选：`POSTSCRIPT/KPDL`→Generic PostScript，`PCL/PCLXL`→Generic PCL 5，`PWG/URF/JPEG/PDF`→Generic IPP Everywhere raster | `drv:///…` 或 foomatic 通用 PPD |

**专用匹配打分**（取最高分，同分取扫描顺序先到者）：

| 分值 | 条件 |
|---|---|
| 100 | 设备 `MDL` == PPD `*1284DeviceID` 的 `MDL`，且 `MFG` 一致（或双方一方为空） |
| 90 | 设备 `MDL` == PPD `*ModelName` |
| 85 | 设备 `MDL` 被 PPD `*ModelName` 包含（≥4 字符），如 `g3020 series` ⊂ `canon g3020 series` |
| 80 | 设备 `make-and-model` 与 PPD `*ModelName` 互相包含（≥6 字符） |
| 75 | 设备 `MDL` 被 PPD `*NickName` 包含（NickName 常带 `Ver.x` 尾巴） |
| 76 | PPD **文件名**（`Epson-L14150_Series.ppd` → `epson l14150 series`）与设备 `MDL`/`make-and-model` 完全一致 |
| 73 | PPD 文件名与设备型号互相包含（≥6 字符），用于 cups-web 之类"文件名即机型名"的队列 PPD |

`/etc/cups/ppd/` 下的 PPD 带队列定制，命中后统一 −2 分，让官方 PPD 优先（例如 `Lenovo_LJ3800DW.ppd` 得 74 分照样能用）。

低于 `MIN_SCORE`（默认 70）视为不匹配，继续下一级。

## 后补驱动：可选升级脚本创建的队列

场景：建队那一刻机器上还没有专用驱动，脚本只好用了免驱或通用兜底；过几天你把厂商 PPD 装上了——那条老队列会不会自动改用专用 PPD？

仅适用于队列名和 URI 都匹配脚本创建记录的队列。 显式设置 `AUTO_UPGRADE_PPD=1`（默认关闭）时，`ensure_index()` 一旦发现 PPD 库里有新文件（索引重建），立刻检查一遍已有队列：能匹配到得分 ≥ `MIN_SCORE` 的专用 PPD，就把队列的 PPD 换掉，**URI、队列名、共享开关都不动**，旧 PPD 先备份到 `STATE_DIR/ppd-backup/<队列>.ppd.<时间戳>`。整个过程写日志（`PPD 升级：…`）。

手动也能跑：

```sh
cups-autosetup.sh --upgrade-ppd                     # 只看：每个队列现在什么驱动、能换成什么
cups-autosetup.sh --upgrade-ppd --apply             # 真换（只换默认允许的那几类）
cups-autosetup.sh --upgrade-ppd --apply --dry-run   # 打印将执行的替换，不发 lpadmin
cups-autosetup.sh --upgrade-ppd --apply --force     # 连"已经在用专用 PPD"的队列也重比一遍
```

换不换，看两件事：

| 判断 | 含义 |
|---|---|
| 原驱动属于 `UPGRADE_PPD_METHODS`（默认 `driverless fallback`） | 当初没专用驱动，现在有了——**换** |
| 原驱动是 `specialist` / `vendor-ppd` / `rule` | 已经在用专用 PPD 了，默认**不动**（防止被低分 PPD 降级）；要重比加 `--force` |
| 候选 PPD 与当前 PPD **内容完全相同**（md5 一致） | 已经是最优，跳过 |
| 设备当前不在线（`lpinfo` 看不到，或只是 URI 写法差个端口） | 跳过，不做猜测式替换；仅允许队列名与设备 URI 均匹配创建记录的队列 |
| 队列前缀不在 `UPGRADE_PPD_PREFIXES` | 跳过（默认 `*` = 脚本创建的队列） |

`--force` 的实际用途：厂商更新了同型号驱动（比如 Canon 6.10 → 6.90 的 PPD 换来换去），这时原驱动是 `specialist`，默认不动，加 `--force` 才会按最新 PPD 重比。

**换 PPD 会保留"进纸来源"默认值**：新 PPD 自带自己的 `*DefaultInputSlot`（Epson 的 escpr2 PPD 是 `Auto`，在 L14150 上 Auto 实际先抓后进纸），直接换会让队列悄悄变回后进纸。所以换之前脚本会把旧的 `*DefaultInputSlot` 记下来，换完之后只要新 PPD 里有这个选项就补回去（`lpadmin -p <队列> -o InputSlot=<原值>`），日志里会写「保留原进纸默认 Cassette」。手工换完 PPD 想改默认进纸，就一条：

```sh
lpadmin -p <队列> -o InputSlot=Cassette     # 纸盒进纸
lpadmin -p <队列> -o InputSlot=RearPaperFeed # 后进纸
lpadmin -p <队列> -o InputSlot=Auto          # 交回驱动自己选
```

（这台 L14150 的 PPD 选项名就叫 `RearPaperFeed`，UI 上显示的却是 "Paper Tray"，别被字面骗了。）

实测（172.19.119.170）：一台 `ZZTEST-UPG` 临时队列原本是 `Printer - IPP Everywhere`（免驱），跑 `--upgrade-ppd --apply` 后变成 `EPSON L14150 Series`（`Epson-L14150_Series-epson-escpr2-en.ppd`，得分 100），md5 由 `3812a1482d…` 变为 `030d1763b5…`，队列仍 idle；10 条真队列队列一条没动。

## 手动改过的驱动不会被覆盖（v1.9）

上面那套自动换 PPD 有个真风险：万一脚本匹配出来的驱动是错的、你手工把队列换成对的 PPD，下次 PPD 库一变动，脚本按"这条队列当初是免驱建的"就又把它换回去了——白改。

v1.9 起脚本会记住"**这份 PPD 是我写进去的**"：每次建队列 / 换 PPD 成功，把当时 `/etc/cups/ppd/<队列>.ppd` 的 md5 记进 `STATE_DIR/ppd.applied.tsv`。之后每次准备动某条队列前先比一次：

| 情况 | 脚本行为 |
|---|---|
| 当前 PPD 的 md5 与基线一致 | 正常逻辑（该升就升，已最优就不动） |
| md5 不一致（被人换过 PPD） | **当场冻结**该队列，写进 `STATE_DIR/pinned.tsv`，日志打 `冻结 <队列>：PPD 已被手动替换（现在是 xxxxxxxx，脚本写入的是 yyyyyyyy）`，此后永不再动，`--force` 也不行 |
| 免驱队列的 PPD md5 变了，但仍是免驱 | 认为是 CUPS 自己重新生成（打印机换纸型/固件升级会重写 PPD），只更新基线，不冻结 |
| 本脚本 1.9 之前的队列没有基线记录 | 首次"接管现状"：把当前 PPD 记为基线，**这一轮不动**，绝不拿旧行为去覆盖既有配置 |

手工控制：

```sh
cups-autosetup.sh --pin Canon_G4010_KLLS00439      # 冻结：以后永远不自动换它的 PPD
cups-autosetup.sh --pinned                          # 看冻结清单 + 每条队列当前认可的基线 md5
cups-autosetup.sh --unpin Canon_G4010_KLLS00439    # 解冻：把当前 PPD 接纳为新基线，重新交给脚本管
```

`PINNED_QUEUES` 可以在配置里一次写一批（支持通配）：`PINNED_QUEUES="Canon_* EPSON_L805_*"`。
`AUTO_FREEZE_MANUAL=0` 可关掉这套保护（退回旧行为，不建议）。

典型用法：某台机器脚本给的驱动不对 → 手工 `lpadmin -p 队列 -P 正确的.ppd` → 脚本下一轮发现 md5 变了，自动冻结并留下日志 → 以后再也不会被覆盖。想改回来，`--unpin` 即可。

## 局域网里别人分享的队列不碰

局域网里常有别的 CUPS（或本机 cupsd 自己）把队列通过 IPP 分享出来。这些不是物理打印机，给它们建队列只会得到一份"二次转手"的队列。默认跳过（`EXCLUDE_CUPS_SHARED=1`），判据三条，命中任一即排除：

| 判据 | 例子 | 为什么靠谱 |
|---|---|---|
| URI 路径含 `/printers/` 或 `/classes/` | `ipp://10.0.0.5:631/printers/Office` | CUPS 队列的固定 IPP 路径；物理机是 `/ipp/print` |
| URI 里带 `_cups` 子类型 | `dnssd://Office._ipp._tcp.local/` 的 `_ipp._tcp,_cups` | CUPS 广播时加的 subtype |
| DNS-SD 的 TXT 里有 `rp=printers/…` 或 `…:631/printers/…` | 本机 cupsd 广播出的队列 | 物理机 TXT 是 `rp=ipp/print`，两者不会混 |

第三条要读 mDNS 的 TXT，所以只在真遇到候选设备时才跑一次 `avahi-browse -rt _ipp._tcp`（最多等 `AVAHI_TIMEOUT` 秒，默认 6），结果按轮缓存，常态零开销。**没装 `avahi-utils` 时这条失效**，只剩前两条 URI 规则。

想确认某台设备会不会被挡，不用等它真的接进来：

```sh
cups-autosetup.sh --check-shared 'dnssd://Office._ipp._tcp.local/'
# 会被排除（判定为局域网 CUPS 分享出来的队列）: dnssd://Office._ipp._tcp.local/
```

它会把当前 DNS-SD 里所有带 `rp=printers/…` 的服务名列出来，方便你看是哪台在分享。真要建这些队列，把 `/etc/cups-autosetup.conf` 里 `EXCLUDE_CUPS_SHARED` 改成 `0`。

## 厂商 backend 报的型号，比打分更权威

`cnijbe2`（佳能）、`cnusbufr2` 这类厂商 backend 无参运行时会自己枚举设备并**直接报出型号**：

```
network cnijbe2://Canon/?port=net&serial=5C-62-5A-DD-1B-DC "Canon G4010 series" "Canon-G4010-series_5C-62-..."
```

这条信息比 PPD 打分可信——厂商在 Linux 上认型号靠的就是 `device-id` 的 `MFG:/MDL:`（对 `cnusbufr2` 做 `strings` 只能看到 `MFG:`/`MDL:`，没有任何 `04a9` 的 VID/PID 表），所以它报出来的就是厂商自己的识别结果。

脚本因此把厂商 backend 当**型号裁判**用：

- 每轮采一次（`VENDOR_VIEW=1`，结果缓存 `VENDOR_TTL` 秒，因为枚举要扫网段），存 `$STATE_DIR/vendor.view`
- `device-id` 缺失、或报的是 `MFG:Generic;MDL:Printer` 这类废物串时，用厂商报的型号顶替
- 专用打分没过阈值时，再拿厂商型号去索引里做一次精确命中（第 1b 级，视同 95 分：低于 `1284DeviceID` 精确匹配的 100，高于 `ModelName` 模糊命中的 85/90）

想先看看厂商都报了什么：

```sh
cups-autosetup.sh --vendor-view
# URI                                                    厂商报的型号              info
# cnijbe2://Canon/?port=net&serial=5C-62-5A-DD-1B-DC     Canon G4010 series        Canon-G4010-series_5C-62-...
```

**顺带修正一个之前的误判**：`EXCLUDE_URI_RE` 里原本带 `cnij`，把佳能自家 backend 发现的设备全屏蔽了。既然它报的是真实物理打印机且型号最权威，现在已从这个默认排除表里去掉。

## 为什么不用 VID/PID 当型号键

USB 接入时 VID:PID 确实是最硬的硬件标识，但它**回答不了"这是哪台机器"**：

| 数据源 | 能回答 | 回答不了 |
|---|---|---|
| `usb://` URI 的 `device-id`（打印机自报 IEEE 1284） | `MFG:Canon;MDL:G4010 series;CMD:…` —— 型号 | —（这才是主键） |
| `/usr/share/cups/usb/*.usb-quirks` | 这颗 PID 要不要 `soft-reset`/`unidir`/`no-reattach`，是否 `blacklist` | 型号（佳能那本 430 条全是裸 PID + `soft-reset`，一个型号名都没有） |
| `usb.ids` / `udev hwdb` | 厂商名（`04a9` → Canon, Inc.） | 新机型的型号（库更新滞后数年） |
| 厂商 INF（Windows 侧） | 型号（`USB\VID_04A9&PID_1796` 是 INF 的硬件 ID） | 那份表在厂商手里，不对外 |

所以脚本不接 VID/PID 型号库，只把 quirk 用起来：`usb://` 设备会按型号名去 `/sys/bus/usb/devices` 反查 VID:PID，命中 quirk 就写一条日志（`blacklist` 会额外警告），免得你事后才发现某台机器必须 `soft-reset` 才能正常出纸。

## USB 接入：1284 device ID 是主键，拿不到就分层退

USB 这条通道上 `lpinfo` 给的 `device-id` 经常是空的——空着就等于"专用 PPD 没输入、通用兜底不知道该按 CMD 选哪个"。所以 USB 设备会按三层依次去拿 1284 ID：

| 顺序 | 来源 | 拿得到什么 | 前提 |
|---|---|---|---|
| 1 | `/sys/class/usbmisc/lp*/device/ieee1284_id` | **完整串**：`MFG/MDL/CMD/DES` | 内核 `usblp` 正占着这台设备 |
| 2 | `/sys/bus/usb/devices/*/ieee1284_id`（设备或接口上） | 同上 | 少数内核会把属性挂在这里 |
| 3 | sysfs 描述符 `idVendor/idProduct/manufacturer/product/serial` | `MFG/MDL/SN/VID/PID`，**没有 CMD** | 一直可用 |

三层的定位都先按 URI 里的 `?serial=` 精确匹配，匹配不到再按 `product` 描述符比对型号名，最后才用"整机只有一台接口类 `0x07`（printer）设备"兜底——**不会**因为"只有一块 U 盘"就认错设备（170 上就插着两块移动硬盘）。

第 3 层能救回型号（专用 PPD 打得准），但没有 `CMD`，通用兜底会跳过并只记一条日志——这是 `usblp` 被 CUPS 的 libusb 抢走后的常态（usbfs 独占，`ieee1284_id` 随之消失）。

诊断：`--usb-id` 会列出每台 `usb://` 设备拿到的 1284 ID、来自哪一层，以及三处 sysfs 路径在不在。

要让第 1 层生效（拿到 CMD），得让 `usblp` 占住设备，容器里还需要 `/dev/usb` 设备节点；只有 `/dev/bus/usb` 时是纯 libusb 路线，走第 3 层。

## 不去重就会重复建队列：三道闸

除"URI 已被队列占用"外，还挡三种重复：

| 闸 | 依据 | 开关 |
|---|---|---|
| 设备级 | `lpstat -v` 现有队列的 device URI 归一（`dnssd/ipp` 取服务名、`socket/lpd` 取主机）后与新设备相同 → 跳过 | 始终生效 |
| **物理身份级** | 用 MAC / 序列号跨通道认出"同一台机器"：ARP 表里的 MAC、`cnijbe2` 的 serial、`usb://` 的 serial、`dnssd` 的 uuid 末 12 位（且要 ARP 能确认）都算 → 命中即当成同一台，`adopt-device` 跳过 | 始终生效 |
| 机型级 | 现有队列 PPD 的 `*ModelName`（以及队列名，解决 `*ModelName: "Printer"` 这种无意义值）归一后与新设备型号相同 → **默认跳过**，只有能证明"是另一台"时才放行 | `SKIP_IF_MODEL_QUEUED=1`（默认）、`MODEL_GATE_IF_PHYS_UNKNOWN=1`（默认） |

物理身份闸解决的是"同一台打印机被 dnssd / ipp / socket / cnijbe2 四条通道各报一遍"这种重复，靠机型名是分不开的。

### 同型号第二台，怎么才不会被误杀（也不会误放行）

型号相同 ≠ 同一台；但"看着不一样"也 ≠ 就是另一台。所以机型闸放行要三条同时成立：

1. 本设备有**硬身份**：`mac:` 或 `sn:`；
2. 同型号的既有队列里也有硬身份（`queued.qmodel` + `queued.phys` 交叉查）；
3. 两边的硬身份一个都对不上。

不满足就按"无法证明是新的一台"保守跳过。这些**不算硬身份**，只用来认同一台、不能用来证明不同：

- 光有 IP（`ip:`）——DHCP 会变、`lpd://BRN_xxx` 那种是主机名不是 IP；
- 佳能 `dnssd` 的 uuid ——它是序列号派生的（如 `…0018bf628dad`），不是 MAC；只有 ARP 表里真有这颗 MAC 时才升级成 `mac:`（EPSON 的 uuid 末 12 位就是真 MAC，这条才有用）。

170 实测（10 个既有队列，默认配置）：5 台 `cnijbe2` 全部命中物理身份闸（`mac:5c625a7a9b70` → `Canon_G7080_series` 等），1 条 `socket://172.19.119.172` 命中 `mac:50579c6b3c61` → `EPSON_L14150_Series`，"将建队列" 0 条，"同型号误放行" 0 条。

这两道闸的效果：**在已经布满队列的机器上跑，不会凭空再造一堆重复队列**。

若三级都拿不到结果（例如 `device-id` 里 `CMD` 为空、URI 又不在 IPP 家族），脚本**只记日志不建队列**——避免给 ESC/P-R、GDI 这类非标准 PDL 的机器建一个印不出东西的队列。

## 安全边界

- **只新建，不删不改**：不会动你已有的队列；某 URI 已被任意队列占用时记一条 `adopt` 就跳过。
- **虚拟设备与二次转手的不碰**：`cups-pdf`/`cups-brf`/`hp` 等 backend 通道、以及局域网 CUPS 分享出来的队列，都只记一条 `skip-shared`/排除就跳过。厂商 backend（`cnijbe2`）不在此列——它枚举到的是真实物理打印机，脚本拿它当型号裁判，建不建队列仍由两道闸决定。
- 建队失败会自动 `lpadmin -x` 回滚刚建的那条，不会留半成品。
- 单实例锁（`$STATE_DIR/.lock`），托管方式（systemd/supervisor/cron）与手工执行不会打架。
- `DRY_RUN=1` 或 `--dry-run` 时只打印决策。
- 每处理一个 URI 立刻写状态文件，重启服务不会重复建。

## 安装

一条命令，装到本机"真能管住进程"的那一边：

```sh
sh install.sh              # 安装 + 启动，可重复执行
sh install.sh --status     # 看装在哪、进程在不在
sh install.sh --uninstall  # 停服务、移除服务定义（队列/状态/配置都留着）
sh install.sh --purge      # 连脚本、配置、状态目录一起删
```

（用 `sh` 调用就不必先 `chmod +x`——从 Windows 打的 tar 包常常丢掉可执行位。）

**升级时别直接覆盖正在运行的脚本**：`sh` 是边读边执行，用 `cp`/`install` 直接 truncate 目标文件会让正在跑的进程读到"半新半旧"的字节，可能出现莫名其妙的误判（实测踩过：旧进程混着新逻辑跑，凭空多建了一条重复队列）。`install.sh` 已经改成写临时文件再 `mv` 原子替换；手工升级也照这个做：

```sh
install -m 0755 cups-autosetup.sh /usr/local/sbin/cups-autosetup.sh.new
mv -f /usr/local/sbin/cups-autosetup.sh.new /usr/local/sbin/cups-autosetup.sh
```

`install.sh` 自己判断用哪种托管：

| 判定 | 条件 | 落点 |
|---|---|---|
| **systemd** | `/run/systemd/system` 存在且 PID1 是 systemd，或 `systemctl is-system-running` 成功 | `/etc/systemd/system/cups-autosetup.service` + `enable --now` |
| **supervisord** | 有 `supervisorctl` 且 `supervisord` 进程在跑 | 按该 supervisord 的 `[include]` 通配符推名字放进 conf.d，再 `reread/update/restart` |
| **cron** | 上面都没有，但有 cron | `/etc/cron.d/cups-autosetup`，每分钟检查进程缺失就拉起 |

容器里 `systemctl` 这个命令存在但连不上 bus（"System has not been booted with systemd"），所以**光看命令在不在不够**，脚本会实打实跑一次 `systemctl is-system-running` 才认。

supervisord 这一支最容易被文件名坑：它的 `[include]` 往往只匹配某个前缀（本机 172.19.119.170 是 `cups-maint-*.conf`），名字不对就静默不加载、`supervisorctl status` 报 "no such process"。所以脚本会去读正在运行的那个 supervisord 的 `-c` 配置，解析 `files =` 通配符，把 `*` 换成 `autosetup` 再落盘（`cups-maint-*.conf` → `cups-maint-autosetup.conf`）；如果机器上已经有一份定义了 `[program:cups-autosetup]` 的 conf，就直接复用它的文件名，不会造出两个同名 program。万一主配置压根没有 `[include]`，脚本会备份后补一段。

日志两份：脚本自己的 `/var/log/cups-autosetup.log`，supervisor 那份在 `/var/log/supervisor/cups-autosetup.{out,err}`。
容器**重建**（不是重启）会丢 `/etc` 下的东西，重建后重跑一次 `./install.sh` 即可。

手工验证：

```sh
cups-autosetup.sh --dry-run        # 看决策，不建队列
cups-autosetup.sh --once           # 真跑一轮（设备都已处理时是静默的）
cups-autosetup.sh --status         # 看记录
cups-autosetup.sh --upgrade-ppd     # 看老队列能不能换新装的驱动
cups-autosetup.sh --pinned          # 看哪些队列被冻结、每条队列当前的 PPD 基线
tail -f /var/log/cups-autosetup.log
```

## 规则文件

`/etc/cups-autosetup.rules`，一行一条，`正则|模型`，正则匹配 `URI<TAB>make-and-model<TAB>device-id<TAB>info` 整串：

```
^usb://Kyocera/ECOSYS%20M1025d|/usr/share/cups/model/kyocera/Kyocera ECOSYS M1025dGDI.ppd
^dnssd://PANTUM|drv:///sample.drv/generic.ppd
```

规则优先于三级自动匹配，用来钉死"自动匹配选错了"的机型。

## 排错

| 现象 | 原因 / 处理 |
|---|---|
| 日志空、CPU 无负载 | 服务没起来：`./install.sh --status` 先看托管在哪，再 `systemctl status cups-autosetup` 或 `supervisorctl status cups-autosetup` |
| `supervisorctl status` 报 no such process | 文件名没落在那个 supervisord 的 `[include]` 通配符里，删掉手放的 conf 重跑 `./install.sh` |
| 改了 conf 但 `reread` 说 "No config updates"、重启后进程命令行还是旧的 | conf 装错目录了：真正生效的只有主配置 `files =` 通配符覆盖到的那个路径（170 是 `/etc/supervisor/conf.d/cups-maint-*.conf`，不是 `/etc/`）。用 `grep -n '^files' $(pgrep -af '[s]upervisord' \| sed 's/.*-c //')` 确认，再按 `./install.sh` 的推断落盘 |
| 装好 PPD 后老队列没换驱动 | 先 `cups-autosetup.sh --upgrade-ppd` 看候选；原驱动是 `specialist`（已在用专用 PPD）时默认不换，加 `--force`。自动升级只在 PPD 库出现新文件（索引重建）时触发 |
| 进程命令行还是 `--watch` | 那是旧版本的参数。`--watch` 已更名为 `--event`（USB 变动即触发），装新版后 `ps -eo args \| grep cups-autosetup` 应显示 `--event` |
| 设备不出现 | `lpinfo -v` 手动看得到吗；DNS-SD 需 `avahi-daemon` 在跑 |
| 一直 `unmatched` | 该设备 `device-id` 里没有 `CMD`，属 host-based/GDI 机型，需要它自己的专用驱动（比如京瓷 GDI 家族要 `rastertokpsl`，别指望通用兜底） |
| 建了队列但打不出东西 | 看 `lpstat -l -p <队列>` 的 PPD 是否选错；用规则文件钉死 |
| 想重来 | `cups-autosetup.sh --forget all`（清记录，队列保留），再删掉错建的队列 |
| 同型号第二台不自动建 | 默认 `SKIP_IF_MODEL_QUEUED=1`。要每台都建，改 `/etc/cups-autosetup.conf` 为 `0` |
| 多台同型号已存在队列、设备仍被跳过 | 看 `/var/lib/cups-autosetup/queued.models` 与 `queued.devices`，确认是"机器已有队列"而非误判 |
| 日志里出现"局域网 CUPS 分享出来的队列" | 正常拦截。要建就直接 `lpadmin` 手动加，或把 `EXCLUDE_CUPS_SHARED` 设为 `0`；用 `cups-autosetup.sh --check-shared <URI>` 复核 |
| 物理打印机被误判成分享队列 | 服务名与某个 CUPS 队列重名了。用规则文件（`.rules`）把它钉到具体 PPD，规则优先于这项排除 |
| 日志里"型号取自厂商 backend" | 正常：该设备 `device-id` 没给出有效型号，用厂商 backend 报的型号顶替 |
| `--vendor-view` 什么都没输出 | 那台机器没装厂商 backend（`VENDOR_BACKENDS` 里的 `cnijbe2`/`cnusbufr2`），或 `VENDOR_VIEW=0` |
| 厂商视图一直不更新 | 缓存 `VENDOR_TTL` 秒（默认 300）。要强制刷新，删 `$STATE_DIR/vendor.view` |
| 我手工换的驱动又被换回去了 | v1.9 起不会了：md5 基线对不上会**冻结**该队列。查 `cups-autosetup.sh --pinned`；日志里有 `冻结 <队列>：PPD 已被手动替换`。想交回脚本管理：`--unpin <队列>` |
| 想把某条队列彻底固定 | `cups-autosetup.sh --pin <队列>`，或配置里 `PINNED_QUEUES="AUTO-* "` |
| 免驱队列 md5 老是变 | 正常：CUPS 会重写 IPP Everywhere 生成的 PPD，脚本只更新基线、不冻结 |

## 文件位置

| 路径 | 作用 |
|---|---|
| `/usr/local/sbin/cups-autosetup.sh` | 主脚本 |
| `/etc/cups-autosetup.conf` | 配置 |
| `/etc/cups-autosetup.rules` | 人工规则 |
| `/etc/systemd/system/cups-autosetup.service` | 服务定义（systemd 环境） |
| `/etc/supervisor/conf.d/*.conf` | 服务定义（supervisord 环境，文件名按 include 通配符推断） |
| `/etc/cron.d/cups-autosetup` | 守护（既无 systemd 也无 supervisord 时） |
| `/var/lib/cups-autosetup/ppd.index` | PPD 索引缓存（自动重建） |
| `/var/lib/cups-autosetup/handled.tsv` | 已处理 URI 记录 |
| `/var/lib/cups-autosetup/queued.models` | 现有队列的机型归一（机型级去重） |
| `/var/lib/cups-autosetup/queued.devices` | 现有队列的设备归一（设备级去重） |
| `/var/lib/cups-autosetup/queued.phys` | 现有队列占用的物理身份（`mac:`/`sn:`/`ip:`/`uuid:` → 队列名） |
| `/var/lib/cups-autosetup/queued.qmodel` | 队列 → 机型归一（判断"同型号的那几条队列有没有可比 MAC/序列号"） |
| `/var/lib/cups-autosetup/ppd-backup/` | `--upgrade-ppd` 换 PPD 前的旧 PPD 备份（`<队列>.ppd.<时间戳>`） |
| `/var/lib/cups-autosetup/ppd.applied.tsv` | PPD 基线：每条队列"脚本写进去的 PPD"的 md5（判断是否被手动改过） |
| `/var/lib/cups-autosetup/pinned.tsv` | 冻结清单：手动改过 / 手工 `--pin` 的队列，永不被自动换 PPD |
| `/var/lib/cups-autosetup/vendor.view` | 厂商 backend 枚举出来的设备与型号（型号裁判，按 TTL 缓存） |
| `/var/lib/cups-autosetup/vendor.models` | 厂商断言过的型号归一（去重后） |
| `/var/log/cups-autosetup.log` | 日志（超过 5 MB 自截断） |
