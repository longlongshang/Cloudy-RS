# Cloudy-RS

Cloudy 的渐进式 Rust 移植，基线为歌词版 `feat/apple-music-lyrics` 的 `8d7ff7e`。当前可运行版本面向 Windows x64。播放器、页面、设置、桌面歌词、迷你窗口和系统集成继续使用现有 Go / MyGo 实现。原版的逐字高亮、弹簧滚动、景深和玻璃效果沿用同一套绘制代码。

## 纯 Rust 独立桌面版（Windows & Linux）

独立窗口 `cloudy-desktop` 与命令行播放器 `cloudy-playback` 完全不依赖 Go、MyGo、`cloudy_core.dll` 或原项目目录，原生支持 **Windows (Direct2D / Win32)** 与 **Linux (Wayland / X11 + tiny-skia + cosmic-text)**。

### Windows 构建与运行

需要稳定版 Rust MSVC、Visual Studio C++ 工具和 Windows SDK：

```powershell
cargo build --release --locked -p cloudy-desktop -p cloudy-playback
.\target\release\cloudy-desktop.exe
```

### Linux 构建、运行与打包（Wayland / X11）

支持 Debian / Ubuntu / Fedora / Arch 等主流发行版，原生适配 Wayland 与 X11，音频通过 CPAL 走 PipeWire / PulseAudio / ALSA，配置与缓存遵循 XDG 规范（`~/.config/cloudy-rs`、`~/.cache/cloudy-rs`）：

```bash
# Debian / Ubuntu 安装音频开发库（Fedora 为 alsa-lib-devel，Arch 为 alsa-lib）
sudo apt-get install -y build-essential pkg-config libasound2-dev

# 编译并启动
cargo build --release --locked -p cloudy-desktop -p cloudy-playback
./target/release/cloudy-desktop

# 一键打包为便携 .tar.gz（含 ~/.local/install.sh）与 Debian .deb 安装包
./scripts/package-linux.sh build/packages
```

Linux 上也可无界面（无需 `$DISPLAY` / `$WAYLAND_DISPLAY`）执行离屏 PNG/BMP 截图验收：

```bash
./target/release/cloudy-desktop --capture preview.png --size 1160x740 --page nowplaying --at 1.5 internal/local/testdata/tagged.m4a
```

> 仓库已附带 GitHub Actions 工作流 [.github/workflows/release-rust-linux.yml](.github/workflows/release-rust-linux.yml)，推送或手动触发后可在 `ubuntu-latest` 自动构建并导出 Linux `.tar.gz` 与 `.deb` 产物。

**已实现的纯 Rust 模块与功能：**

- **网络与账号 (`crates/netease`)**：纯 Rust EAPI AES-128-ECB 加密、网易云扫码登录（二维码渲染与状态轮询）、发现推荐歌单与排行榜、每日推荐、私人 FM（默认/熟悉/探索模式与不喜欢移出）、红心喜欢与听歌打卡（scrobble）、歌手详情（热门单曲与专辑）、单曲/歌手/歌单/专辑/播客五类搜索、歌单与专辑详情、播客电台与节目列表、音乐云盘列表与删除、歌曲/节目热门与最新评论及点赞、在线音质选择与流地址解析、LRC/YRC/翻译/音译歌词拉取、本地磁盘音频与封面缓存、带进度回调的离线歌曲+封面+歌词批量下载。
- **配置与本地曲库 (`crates/storage`)**：独立 `Cloudy-RS` 隔离数据目录（Windows `%APPDATA%\Cloudy-RS` / Linux XDG `~/.config/cloudy-rs`）、原子 JSON 写入、设置持久化、持久化离线下载队列（断点恢复与失败重试）、播放队列与历史记录恢复、多文件夹本地音乐递归扫描与增量标签索引。
- **音频引擎 (`crates/playback` + `cloudy_core`)**：Symphonia 无损解码（MP3/FLAC/M4A/AAC/ALAC/WAV/AIFF/OGG）、精确跳转、重采样、音频输出设备枚举与实时热切换、ReplayGain 响度均衡（防削波）、0.5×–2.0× 播放倍速、切歌平滑淡入、9 种预设与 10 段均衡器/混响/8D/360° 空间音效实时切换、48 段双声道实时 FFT 频谱与响度分析。
- **原生跨平台界面与系统集成 (`crates/desktop`)**：Windows 使用 Direct2D + DirectWrite，Linux 使用纯 Rust `winit` + `softbuffer` + `tiny-skia` + `cosmic-text`（含三遍可分离高斯景深模糊与系统/内嵌中文字体自动回退）；共同提供浅色/深色/跟随系统主题、主题色与封面取色、发现页 4 卡交互日历卡组、私人 FM / 歌手 / 播客 / 云盘 / 下载管理 / 本地 / 最近多页壳、悬浮播放栏、正在播放页（5 种动态背景：丝绸/烟雾/波纹/隐现/静态 + 省电模式、Apple Music 交错弹簧歌词、景深模糊、焦点缩放、逐字高亮与柔光、律动/分析/队列页签）、右侧评论抽屉与播放队列抽屉、可置顶 360×112 迷你播放器模式、跨平台纯 Rust Discord Rich Presence（Windows Named Pipe / Linux Unix Socket）、设置与音效弹窗、文件/文件夹拖放、快捷键与可锁定穿透的桌面悬浮歌词窗口（Windows 另含系统托盘与全局媒体热键；Linux 文件/目录对话框支持 `zenity`/`kdialog`，剪贴板支持 `wl-paste`/`xclip`/`xsel`）。

快捷键：空格暂停/继续，左右键切歌，上下键调音量，M 静音，F11 全屏，Esc 关闭弹窗或返回。

尚未迁入纯 Rust 独立版的少量扩展功能（智能转场 AutoMix、本地 Qwen3-ASR 播客字幕、听歌识曲、云盘音频上传、SMTC/MPRIS 系统媒体中心、液态玻璃 WGSL 着色器、MCP 自动化与自动更新）仍由下面的兼容版提供。打包时请区分 `cloudy-desktop` 和 `Cloudy-RS.exe`。

## 兼容版构建和启动

需要 Windows x64、稳定版 Rust MSVC、Visual Studio C++ 工具、Windows SDK 和符合 [go.mod](go.mod) 版本要求的 Go。在项目根目录运行以下命令。

```powershell
cargo run --release --locked -- --build-only
.\build\windows-amd64\Cloudy-RS.exe
```

也可执行 `cargo run --release --locked` 完成构建后直接启动。日常运行双击 `build\windows-amd64\Cloudy-RS.exe` 即可。同一目录中的 `cloudy_core.dll`、`fonts` 和 `icon.png` 应一并保留。要另存便携版和安装包，可用 `.\scripts\package-windows.ps1 -OutputDir .\build\packages`，输出目录中已有的同名文件不会被覆盖。

Cloudy-RS 使用独立的应用标识、配置、登录信息和自动化连接。首次运行需要重新登录。当前没有独立的更新源，为防止原版安装包覆盖此版本，已停用原版更新检查。应用显示的 1.5.1 是所用 Cloudy 基线版本。

## Rust 已接入的功能

| 功能 | Rust 源码 | 与现有界面的连接 |
| --- | --- | --- |
| LRC 时间戳和网易云 YRC 逐字时间 | [lyrics.rs](src/lyrics.rs) | [歌词转换](internal/lyrics/native.go) 一次传入整份歌词，原有翻译、音译、时间排序和绘制逻辑继续使用解析结果 |
| 频谱、调性与智能转场中的 1024 和 4096 点 FFT | [spectrum.rs](src/spectrum.rs) | [播放分析](internal/player/analysis.go)、[音频流](internal/player/stream.go)、[转场](internal/automix/beats.go) 共用同一个入口 |
| WAV、RF64、AIFF 和 AIFC 头解析及 PCM 解码 | [pcm.rs](src/audio/pcm.rs) | [流式读取](internal/player/pcm_native.go) 使用已有缓冲区读取头信息，按块解码为双声道 |
| 均衡器、人声、低高音、空间音效、混响和响度压缩 | [effects.rs](src/audio/effects.rs) | [播放器](internal/player/effects.go) 为各解码流保留独立状态，支持跳转清理和两秒渐变 |

[程序边界](src/lib.rs) 使用带版本的 C 函数和调用方提供的缓冲区。Windows x64 从程序所在目录加载动态库。缺库、接口不兼容、输入不支持或使用其他平台时，相关计算可回退到 Go。直接 `go build` 不会构建或打包 Rust 库。

## 独立 Rust 播放模块

[cloudy-playback](crates/playback) 可以单独编译，不依赖 Go、MyGo 或外部 cloudy_core.dll。它提供本地队列、解码、音效处理、重采样和系统默认音频设备输出。现有桌面版仍由 Go 控制播放队列和设备。

```powershell
cargo build --release --locked -p cloudy-playback
.\target\release\cloudy-playback.exe --check internal\player\testdata\seek.flac internal\player\testdata\sine.m4a
```

`--check` 使用静音输出验证整个队列。将其换成 `--play` 可通过默认设备播放，初始音量为 50%。输入命令后回车即可控制播放。用 `p` 暂停或继续，`n` 和 `b` 切歌，`s 12.5` 定位到 12.5 秒，`v 30` 调至 30%，`m` 切换播放模式，`q` 退出。

## 校验

在 PowerShell 执行。测试通过绝对路径加载动态库，库缺失时会报告错误。对照测试逐项比较原版的歌词文本、顺序、时间及频谱复数结果。

```powershell
cargo fmt --all --check
cargo clippy --workspace --all-targets --locked -- -D warnings
cargo test --workspace --locked
cargo build --release --locked --lib
$dll = (Resolve-Path -LiteralPath 'target/release/cloudy_core.dll').Path
$native = "-X 'netease-music-mygo/internal/rustcore.linkedLibrary=$dll'"
go vet ./internal/...
go test -count=1 -ldflags $native ./internal/rustcore ./internal/lyrics ./internal/player ./internal/automix
go test -ldflags $native ./internal/lyrics ./internal/rustcore -run '^$' -bench 'BenchmarkLyricsParsers|BenchmarkSpectrumFFT' -benchmem -benchtime=400ms -count=3
```

如需验证窗口、播放和鼠标键盘交互，先完成上面的桌面构建，再运行以下命令。测试使用独立、静音、未登录的配置，并检查 Rust 库是否加载。专辑页面测试需要联网。

```powershell
go -C mcp build -o ../build/cloudy-dev-mcp.exe .
node mcp/verify-live.mjs .\build\cloudy-dev-mcp.exe
```

## 原项目说明

下方保留原版的功能介绍、截图、构建和发布说明。下方的下载与更新链接指向原项目，Cloudy-RS 的本地构建方式见本页开头。

<div align="center">

<img src="resources/icon.png" width="128" alt="Cloudy 图标">

# Cloudy

**原生、轻量的第三方网易云音乐桌面客户端**

[![最新版本](https://img.shields.io/github/v/release/nya-owo/cloudy?label=%E6%9C%80%E6%96%B0%E7%89%88%E6%9C%AC&color=e0606a)](https://github.com/nya-owo/cloudy/releases/latest)
[![下载量](https://img.shields.io/github/downloads/nya-owo/cloudy/total?label=%E4%B8%8B%E8%BD%BD&color=e0606a)](https://github.com/nya-owo/cloudy/releases)
[![Stars](https://img.shields.io/github/stars/nya-owo/cloudy?label=Stars&color=e0606a)](https://github.com/nya-owo/cloudy/stargazers)
![平台](https://img.shields.io/badge/Windows%20%C2%B7%20macOS%20%C2%B7%20Linux-555)
[![许可证](https://img.shields.io/badge/license-AGPL--3.0-555)](LICENSE)
[![QQ 交流群](https://img.shields.io/badge/QQ%20%E4%BA%A4%E6%B5%81%E7%BE%A4-573579446-12b7f5)](#交流与反馈)

[下载](#下载) · [界面一览](#界面一览) · [功能](#功能) · [交流与反馈](#交流与反馈) · [构建](#构建) · [更新日志](CHANGELOG.md)

<img src="docs/media/demo-nowplaying.webp" width="860" alt="正在播放页：丝绸背景随封面变色，歌词逐字点亮">

<sub><a href="https://github.com/nya-owo/cloudy/raw/main/docs/media/demo.mp4">下载 24 秒演示视频</a>（无声，7.5 MB）</sub>

</div>

## 本分支说明 (feat/apple-music-lyrics)

**基线版本**：当前分支已同步合并上游原项目 [nya-owo/cloudy](https://github.com/nya-owo/cloudy) 至 **v1.5.1**，并同步 `upstream/main` 的后续提交至 [`13d00b1`](https://github.com/nya-owo/cloudy/commit/13d00b1)。

### 核心改动

- **Apple Music 风格歌词动效**：实现弹簧物理滚动（Spring Physics）与上下行交错延迟（Staggered Delay），让歌词随演唱自然过渡。
- **景深模糊与焦点缩放**：非高亮行随距离呈现高斯模糊与透明度衰减，高亮行以左侧为锚点微幅缩放；手动滚动时自动解除模糊，停止滚动后恢复跟随与聚焦。
- **逐字歌词与跟唱高亮**：关闭「整行亮起」后，有逐字时间的歌词会随演唱点亮。「界面动画」设为「完整」时使用上游的平滑跟唱高亮，设为「精简」或「关闭」时使用原版逐字渐亮。

### 下载与使用

前往 [本仓库 Releases](https://github.com/longlongshang/cloudy/releases) 查看已发布的歌词版，提供 Windows x64 便携版与安装包。当前本地构建版本为 **1.5.1**。

- **便携版（ZIP）**：解压全部文件后直接运行 `Cloudy.exe`，保留同目录的字体和图标资源。
- **安装包（EXE）**：运行安装程序，按向导完成安装后启动 Cloudy。

安装支持本仓库更新源的歌词版后，可在「设置 → 关于」顶部检查更新。标签与附件格式见 [歌词版发布流程](RELEASING.md#apple-music-歌词版)。

以下保留原作者的项目文档；下载本分支版本请使用上方链接。

---

Cloudy 由 nya 维护，基于 [egoist/mygo-cloudmusic](https://github.com/egoist/mygo-cloudmusic) 修改，用 Go 和 [MyGo](https://github.com/egoist/mygo) 编写。界面全部由应用自己绘制，不用 WebView，Windows 安装包约 28 MB。

本项目与网易云音乐官方无关，音乐版权归各权利人所有。

## 界面一览

### 封面的颜色，铺满整个播放页

播放页背景会从当前封面取色，换一首歌就换一种气氛。

<img src="docs/media/cover-colors.jpg" alt="六首歌的播放页，背景各自取自封面">

背景共有十种，静态、烟雾、丝绸和隐现跟着封面变色，其余默认用自己的配色，也可以打开「颜色跟随封面」。丝绸会被鼠标搅动，低音来时颜色微微起伏；波纹是夏日泳池，鼓点一响荡开一圈水纹；隐现是封面色的流光上浮着一层方格像素，鼓点来时流得更快。

<img src="docs/media/backdrops.jpg" alt="九种播放页背景">

### 首页是一本可以翻页的台历

每日推荐、风格推荐、私人雷达、私人 FM、听歌周报各占一页。把卡片往上拉，或点右侧的书签，纸页会朝你翻起。

<img src="docs/media/demo-calendar.webp" alt="首页台历翻页">

### 液态玻璃

播放栏、菜单、弹窗和设置都可以用玻璃材质，透明度和折射强度可调，也能按位置分别选液态玻璃或毛玻璃。

<img src="docs/media/demo-glass.webp" alt="列表从玻璃播放栏下滚过">

### 「律动」视图

有流光、云阶、倾诉三种歌词效果：云阶把一句错落地分行弹出，倾诉拆成几行大字，唱到的字逐渐放大。还能让每个字唱到时迸出火花。

<img src="docs/media/demo-flow.webp" alt="律动歌词">

### 听得见，也看得见

「分析」页实时显示立体声频谱、频谱瀑布、响度（LUFS）、峰值、速度（BPM）和调性。

<img src="docs/media/demo-analysis.webp" alt="歌曲分析页">

### 设置

每一行只有名称和一个控件，说明在鼠标停在名称上时才出现，左上角可以搜索。

<img src="docs/media/settings.jpg" alt="播放页设置：选择背景">

## 功能

<table>
<tr>
<td width="50%" valign="top">

**听歌**

- 逐字歌词，原文、意译、音译随时切换
- 桌面歌词：横排或竖排，五种样式，配色、字体可选，可锁定，全屏时也能显示
- 迷你窗口：置顶小窗，能切歌、拖进度、调音量
- 音效：原声、流行、摇滚、爵士、古典、电子等 9 种预设，10 段均衡器，8D / 360° 环绕，低音、声场、人声、混响可调
- 智能音效按曲风调音，情绪调音按歌曲情绪和歌词调音
- 音量均衡、无缝播放和淡入淡出
- 听歌识曲（Windows）：听电脑正在播放的声音认歌，从听到的位置接着放
- 支持标准到 Hi-Res、超清母带音质，边下边播

</td>
<td width="50%" valign="top">

**发现与管理**

- 风格漫游：语种、心情、场景、曲风可以叠加
- 私人 FM、心动模式、历史日推、听歌周报
- 云盘：上传、删除、读取你上传的歌词
- 下载：按歌手、专辑分文件夹，自定义文件名，写入标签、封面和歌词
- 本地音乐：MP3、FLAC、M4A、WAV、AIFF、WMA、DSD
- 私信、评论、歌曲百科
- 歌单、专辑、搜索结果里批量操作

</td>
</tr>
<tr>
<td valign="top">

**界面与动效**

- 面板从按钮里长出来，关闭时收回去
- 封面在卡片和详情页之间飞入飞出
- 深浅色切换时，新主题从按钮处以圆形扩散开
- 主题色自选，也可跟随系统或封面
- 侧栏可以排序、隐藏
- 省电模式，一键关掉玻璃、微光和动态背景

</td>
<td valign="top">

**好用的小事**

- 任务栏缩略图：封面和播放按钮（Windows）
- 全局快捷键，每一项都能自己录制
- 单实例，开机启动，托盘常驻
- 后台静默时回收内存
- 触屏（实验性，仅 Windows）
- 应用内更新，可选镜像源
- AI 控制：Claude Code、Codex 可通过 [cloudy-dev MCP](mcp/README.md) 操作 Cloudy

</td>
</tr>
</table>

<details>
<summary><b>继承自原项目的功能</b></summary>

- 扫码登录，登录态保存在系统凭据存储中
- 每日推荐、推荐歌单、排行榜、我的歌单
- 搜索单曲、歌手、专辑、歌单、用户与播客，输入时显示搜索建议
- 歌手页、专辑页与用户页
- 播客：浏览、收听、订阅；可在本机把节目转写成字幕（Qwen3-ASR）
- 退出后再打开，从上次的播放队列与进度继续
- 听过的歌曲缓存在本机，再次播放无需等待
- 浅色 / 深色 / 跟随系统

</details>

## 下载

到 [Releases](https://github.com/nya-owo/cloudy/releases/latest) 下载，安装包排在文件列表最前面。amd64 是 x64 / Intel，arm64 是 ARM64 / Apple 芯片。

| 系统 | 文件 | 状态 |
|---|---|---|
| Windows | `Cloudy-<版本>-<架构>-windows-setup.exe` | |
| macOS 13.0+ | `Cloudy-<版本>-<架构>-macos.dmg` | 实验性 |
| Linux | `Cloudy-<版本>-<架构>-linux.deb` | 实验性 |

<details>
<summary><b>Windows</b>：安装时提示「已保护你的电脑」怎么办</summary>

安装包没有代码签名，Windows 可能拦截。点「更多信息」，再选「仍要运行」。

</details>

<details>
<summary><b>macOS</b>：首次打开提示「已损坏」怎么办</summary>

下载对应架构的 `.dmg` 并拖入「应用程序」。安装包没有经过 Apple 签名和公证，首次打开若提示“已损坏，无法打开”，在终端执行一次：

```bash
xattr -cr /Applications/Cloudy.app
```

也可以用一行命令安装最新版，这样装的不会被拦：

```bash
curl -fsSL https://github.com/nya-owo/cloudy/releases/latest/download/install.sh | sh
```

未签名的 macOS 构建会把登录态保存在用户数据目录的私有文件（`0600`）中，避免自动更新后反复弹出钥匙串密码或丢失登录。

</details>

<details>
<summary><b>Linux</b>：安装方式与已知限制</summary>

推荐用上面同一行命令安装，装在 `~/.local` 里，不需要 root，之后能在软件里自动更新。Debian / Ubuntu 也可以用 `sudo apt install ./Cloudy-*-linux.deb` 安装 `.deb`，但这样装的版本不能自动更新。需要 GTK 3；声音走 PulseAudio / PipeWire，没有时用 ALSA。登录态存在系统钥匙串，没有钥匙串服务时改存私有文件。

还没有在真机上充分测试，以下功能暂不可用或受限：

- 桌面歌词锁定后鼠标不能穿透
- Wayland 下窗口位置记不住，全局快捷键要经系统授权
- 没有任务栏缩略图和缩略图按钮
- 不能选择音频输出设备
- 本地音乐文件夹不会自动刷新

反馈时请写上发行版和桌面环境（GNOME / KDE…，X11 还是 Wayland）。

</details>

## 交流与反馈

- **QQ 交流群：573579446**，聊使用、问题和新功能
- 遇到 bug 或有功能建议，欢迎到 [Issues](https://github.com/nya-owo/cloudy/issues) 反馈

## 构建

需要 Go 1.27+。

```bash
go tool mygo dev     # 开发模式运行
go tool mygo build   # 打包到 build/
go test -timeout 45m ./...  # 运行测试（internal/app 超过默认的 10 分钟）
go run ./scripts/testshard       # 只跑 internal/app，分 8 个进程同时跑
```

## 支持 Cloudy

- [爱发电](https://ifdian.net/a/nya12138)
- [微信、支付宝](docs/sponsor.md)

## 贡献者

<a href="https://github.com/nya-owo/cloudy/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=nya-owo/cloudy" alt="贡献者">
</a>

Cloudy 由 **nya-owo** 开发并维护，同时借助 AI 编程助手 **Claude**（Anthropic）和 **OpenAI Codex** 协助完成开发工作。感谢每一位提 PR、提 Issue 的朋友。

## 致谢

- [egoist/mygo-cloudmusic](https://github.com/egoist/mygo-cloudmusic)：本项目修改自它，原作者 egoist
- [MyGo](https://github.com/egoist/mygo)：原生 UI 与应用框架
- [Lucide](https://lucide.dev)：部分图标（ISC 许可）
- [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi)：eapi 加密与登录流程的参考
- [folia-major](https://github.com/chthollyphile/folia-major)：歌词动画效果的参考
- [sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx)、[Qwen3-ASR](https://github.com/QwenLM/Qwen3-ASR) 与 [Silero VAD](https://github.com/snakers4/silero-vad)：本机语音识别

## 许可证

[AGPL-3.0](LICENSE)
