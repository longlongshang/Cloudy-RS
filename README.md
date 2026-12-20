# Cloudy-RS

Cloudy 歌词版（基线为 `feat/apple-music-lyrics` 的 `8d7ff7e`）的 **100% 纯 Rust 原生重写版**，支持 **Windows** 与 **Linux**。整个仓库已完全移除 Go 与 MyGo 遗留代码，所有音频引擎、歌词、网络、识别、系统集成、自动化协议与原生桌面界面均由 Rust 独立实现。

## 跨平台构建与运行

独立桌面程序 `cloudy-desktop` 与命令行播放器 `cloudy-playback` 不依赖 Go、MyGo、WebView 或原项目目录，原生支持 **Windows (Direct2D / DirectWrite / Win32)** 与 **Linux (Wayland / X11 + tiny-skia + cosmic-text)**。

### Windows（Direct2D / Win32）

需要稳定版 Rust MSVC、Visual Studio C++ 工具和 Windows SDK：

```powershell
cargo build --release --locked -p cloudy-desktop -p cloudy-playback
.\target\release\cloudy-desktop.exe

# 打包便携版 ZIP（可选传入 -MakeNsis 生成 NSIS 安装包）
.\scripts\package-native-windows.ps1 -Revision r6

# 无 Go/MyGo 独立源码归档与端到端构建验证
.\scripts\verify-standalone.ps1
```

打开音频文件时，播放器会读取同目录下同名的 TTML、KRC、YRC 或 LRC 歌词（含 `.tlyric.lrc` 与 `.roman.lrc`）。在线歌曲缺少逐字时间时，默认尝试其他来源，可在「设置 → 歌词与播放 → 其他来源逐字歌词」关闭。播放队列会保留随机顺序与播放位置，重新打开时保持暂停。

Windows 集成系统媒体会话（SMTC：曲名、封面、进度、切歌、定位）、任务栏播放进度条（`ITaskbarList3`）与主题自适应缩略图控制按钮（上一首 / 播放暂停 / 下一首 / 红心）、系统托盘与全局媒体键。使用 `--isolated` 可在隔离配置中静音调试，不注册托盘、全局媒体键和系统媒体会话：

```powershell
.\target\release\cloudy-desktop.exe --isolated --page nowplaying --size 1050x700 --at 1.75 --capture preview.bmp tests\fixtures\local\tagged.m4a
```

### Linux（Wayland / X11）

支持 Debian / Ubuntu / Fedora / Arch 等主流发行版，原生适配 Wayland 与 X11，音频通过 CPAL 走 PipeWire / PulseAudio / ALSA，系统媒体控制通过 D-Bus 实现 **MPRIS2**（`org.mpris.MediaPlayer2.cloudy_rs`），配置与缓存遵循 XDG 规范（`~/.config/cloudy-rs`、`~/.cache/cloudy-rs`）：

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
./target/release/cloudy-desktop --capture preview.png --size 1160x740 --page nowplaying --at 1.5 tests/fixtures/local/tagged.m4a
```

> 仓库附带双平台 GitHub Actions 工作流：[.github/workflows/test.yml](.github/workflows/test.yml)（Windows 独立源码验证与便携包）与 [.github/workflows/release-rust-linux.yml](.github/workflows/release-rust-linux.yml)（Ubuntu 自动测试、离屏渲染冒烟检查，并导出 Linux `.tar.gz` 与 `.deb` 产物）。

## 纯 Rust 模块架构与已实现功能

| Crate / 模块 | 职责与核心能力 |
| --- | --- |
| `cloudy_core` (`src/`) | 纯 Rust LRC/YRC/KRC/TTML 逐字歌词解析与多源融合、1024/4096 点 FFT 频谱分析、WAV/RF64/AIFF 无损解码、10 段 EQ/混响/8D/360° 空间 DSP 音效、网易云音频指纹引擎 `afp`（8 kHz 重采样 + 2048 点 Hamming FFT 峰值提取 + zlib 封包） |
| `crates/netease` | 纯 Rust EAPI AES-128-ECB 加密、扫码登录、发现推荐与排行榜、日推、私人 FM、红心与打卡、歌手/专辑/歌单/播客/5 类搜索、评论与点赞、**音乐云盘 5 步流式上传**（`lofty` 自动读取标签）与删除、**听歌识曲**（AES-ECB 音频指纹匹配 + 断点续播定位）、磁盘音频/封面缓存与断点续传离线下载 |
| `crates/storage` | 独立 `Cloudy-RS` 隔离目录（Windows `%APPDATA%\Cloudy-RS` / Linux XDG `~/.config/cloudy-rs`）、原子 JSON 写入、设置/下载队列/播放会话持久化、多文件夹本地音乐扫描与增量索引 |
| `crates/playback` | Symphonia 无损解码（MP3/FLAC/M4A/AAC/ALAC/WAV/AIFF/OGG）与渐进式 HTTP 流式缓存播放、精确跳转、重采样、音频设备热切换、ReplayGain 响度均衡、0.5×–2.0× 倍速、淡入、**AutoMix 智能转场引擎**（节拍网格 + Krumhansl-Schmuckler 调性 + 4 种策略 + 220 Hz 低频交叉淡入淡出）、`cpal` 系统音频环回 / 麦克风录音采集、零外部依赖动态加载 `sherpa-onnx`（Silero VAD + Qwen3-ASR 本地播客字幕转写） |
| `crates/desktop` | Windows Direct2D/DirectWrite 与 Linux `winit`+`softbuffer`+`tiny-skia`+`cosmic-text` 双渲染后端；浅色/深色/跟随系统主题、主题色与封面取色、发现页 4 卡交互日历卡组、私人 FM / 歌手 / 播客 / 云盘 / 下载 / 本地 / 最近页面、正在播放页（5 种动态背景 + Apple Music 交错弹簧歌词/景深模糊/焦点缩放/逐字柔光 + 律动/分析/队列/本地 AI 字幕）、评论与队列抽屉、听歌识曲弹窗、360×112 迷你播放器、可穿透桌面悬浮歌词、**Windows SMTC & 任务栏进度/缩略图按钮**、**Linux MPRIS2**、纯 Rust Discord Rich Presence、**纯 Rust 本地自动化协议服务**（`automationProtocol = 4`，Windows/Unix Domain Socket） |

快捷键：空格暂停/继续，左右键切歌，上下键调音量，M 静音，F11 全屏，Esc 关闭弹窗或返回。

## 命令行播放与校验

```powershell
# 代码格式、零警告 Clippy 与全工作区单元测试
cargo fmt --all --check
cargo clippy --workspace --all-targets --locked -- -D warnings
cargo clippy -p cloudy-desktop --features soft-renderer --all-targets --locked -- -D warnings
cargo test --workspace --locked
cargo test -p cloudy-desktop --features soft-renderer --locked

# 命令行无头音频解码校验（将 --check 改为 --play 可直接播放）
cargo build --release --locked -p cloudy-playback
.\target\release\cloudy-playback.exe --check tests\fixtures\player\seek.flac tests\fixtures\player\sine.m4a
```

`cloudy-playback --play` 支持交互命令：`p` 暂停/继续，`n`/`b` 切歌，`s 12.5` 定位到 12.5 秒，`v 30` 调音量至 30%，`m` 切换播放模式，`q` 退出。

`Cloudy-RS` 使用独立的应用标识、配置与自动化套接字（默认 `%TEMP%\cloudy-rs-automation.sock` / `/tmp/cloudy-rs-automation.sock`，可用 `CLOUDY_AUTOMATION_SOCKET` 覆盖），不会读取或修改原 Go 版 Cloudy 的登录态与数据。

## 原项目说明

下方保留上游原版 Cloudy（Go / MyGo）的功能介绍与致谢信息作为设计参考；下方的下载与更新链接指向原项目，Cloudy-RS 的构建方式见本页开头。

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
