# cloudy-dev MCP

Cloudy-RS 使用独立的 `cloudy-rs-automation.sock`。先在项目根目录执行 `cargo run --release --locked -- --build-only`，再构建本项目的 MCP。连接信息中 `app.rust_core` 为 `true` 表示已加载 Rust 动态库。

让 Claude Code、Codex 直接操作 Cloudy：读页面和控件、点按钮、输入、放歌、截图，也能跑源码回归。默认操作的是你自己正在用、已经登录网易云账号的 Cloudy。窗口藏在托盘里或最小化时同样能用，而且不会动你的鼠标和键盘。

## 工作方式

AI 控制是隐性的，设置里没有开关。Cloudy-RS 一启动就在 `%TEMP%\cloudy-rs-automation.sock` 上监听，只有你的 Windows 账户能连上。放在临时目录，是因为这台电脑上 AppData 里其他目录的 Unix 套接字会报“参数无效”，框架的单实例锁也放在临时目录。

MCP 服务器 `cloudy-dev-mcp.exe` 连到这个套接字，把下面这些工具提供给 AI。

| 工具 | 作用 |
| --- | --- |
| `app_state` | 当前页面、登录账号、正在播放、播放队列、各窗口是否可见或最小化 |
| `app_action` | 执行 Cloudy 自己提供的命令：跳转页面、打开设置或正在播放、听歌识曲弹窗、播放、暂停、切歌、跳转进度、调音量、迷你窗口、桌面歌词、显示或隐藏窗口等。完整清单和每个命令的参数、副作用由 Cloudy 在连接时报给 MCP，`app_session` 的 `status` 里 `app.actions` 能看到 |
| `ui_inspect` | 读取窗口里的控件：编号、角色、文字、位置、可用动作 |
| `ui_input` | 点击、双击、右键、移动、拖动、滚动、按键、输入文字，执行控件动作，或模拟触屏手指（轻点、长按、滑动） |
| `ui_capture` | 把窗口画面保存成 PNG，也可以直接返回图片 |
| `app_session` | 连接、启动或断开 Cloudy（见下） |
| `workspace_info`、`run_checks`、`capture_scene` | 核对工作树，跑歌词或正在播放回归，生成固定场景截图 |

其他工具在没有会话时会自己去连你的 Cloudy。`app_session` 用来决定连哪一个：

- `{"action":"start"}`：连你的 Cloudy。它没在运行就先启动已安装的版本，加 `"background":true` 时启动后直接藏在托盘里。
- `{"action":"start","source":"worktree"}`：Cloudy 没在运行时，按配置的工作树构建一份，用你的数据和登录启动。版本号会比工作树高一个补丁号并带 `-dev`，所以不会弹更新。
- `{"action":"start","profile":"isolated"}`：按工作树构建一份隔离的、未登录的 Cloudy，和你的 Cloudy 同时运行，MCP 退出时一起退出。之后工具不会再自动改连你的 Cloudy，测试动作不会落到你的账号上。它默认藏在托盘里（托盘图标照常显示）并且静音，加 `"visible":true` 显示窗口，加 `"audible":true` 出声。

## 静默操作

- 输入不动你的鼠标和键盘，窗口藏在托盘里或最小化时也能读、能点、能截图。
- `show`、`restore` 默认只显示窗口，不抢焦点，也不挡在你正在用的窗口前面。加 `"focus":true` 才会激活窗口。
- 这些操作会影响窗口以外的地方：放歌会出声，用在你的 Cloudy 上还会改播放队列和听歌记录；迷你窗口和桌面歌词会出现在桌面上；菜单里的「复制」会写剪贴板；「打开文件夹」会打开资源管理器。MCP 的说明要求 AI 在你的 Cloudy 上只有你要求时才放歌或改账号内容，并在操作前说明会有哪些影响。

## 注意

- 指针输入分批送达，按下、每段移动和松开之间隔约两帧，和真人操作一样，进度条这类控件才能正常响应。
- `tap`、`long_press`、`swipe` 模拟触屏上的一根手指，走的是窗口真实的触屏手势：滑动会滚动手指下面的内容，落在进度条、音量条、标题栏这类按住拖动的地方时则和鼠标一样拖动；轻点算单击，长按算右键。
- 「正在播放」静止 3 秒后会进入安静模式（`app_state.now_playing_calm`），这时第一次按下只负责唤醒。先移动两次指针，等控件坐标稳定后再点或拖。
- 打开「正在播放」时，底部播放栏和面板里会短暂各有一根「播放进度」，等只剩一根再操作。
- 窗口在后台时，每次输入后会补画一帧，动画按真实时间推进。
- 窗口在后台时没有显示器要帧，动画只在读控件、输入、截图时各推进一帧。关掉「正在播放」这类会收起的面板后，先反复 `ui_inspect` 到它的控件消失，再去点它下面的东西，否则会点在还没收完的面板上。
- AI 的操作不会把窗口带到前台，也不会抢键盘：打开设置、从迷你模式回到主窗口、模拟手指轻点，窗口都待在原处，回到主窗口时它显示在你正在用的窗口后面。AI 切换迷你模式时不放变形动画。要把窗口拿到前面，用 `app_action` 的 `show` 或 `restore`，加 `focus`。
- MCP 调用的 go、git、tasklist 都不开控制台窗口。
- 截图是 CPU 重画的最后一帧。已经上传到显卡、内存里不再保留的图片会画成透明。

## 命令清单来自应用

Cloudy 有哪些命令、能打开哪些页面，都写在应用里（`internal/app/automation_actions.go` 的 `automationActions` 和 `automation.go` 的 `automationPages`），连接时随 `hello` 报给 MCP。应用新增命令或页面时，旧的 MCP 照样能用，不用重新构建。新命令需要的新参数放在 `app_action` 的 `args` 里，MCP 原样转给应用。`automationProtocol` 只在旧版本会读错的改动时才加一。

## 安装和注册

只有 `mcp/` 本身改了才需要重新安装。下面这条命令一次完成构建、安装和验收（加 `--no-verify` 跳过验收）。正在运行的 MCP 会继续用旧程序，在 Claude Code 里用 `/mcp` 重连、重启 Codex 后才换成新的：

```powershell
node mcp/install.mjs
```

第一次注册：

```powershell
claude mcp add-json --scope user cloudy-dev '{"type":"stdio","command":"C:/Users/<你>/AppData/Local/cloudy-dev-mcp/cloudy-dev-mcp.exe","args":["-root","<Cloudy 工作树>","-go","<go.exe>","-gowork","<go.work 或 auto>","serve"]}'
```

Codex 在 `~/.codex/config.toml` 里加一段 `[mcp_servers.cloudy-dev]`，`command` 和 `args` 同上，`tool_timeout_sec = 900`（第一次构建工作树要几分钟）。

## 验收

```powershell
node mcp/verify-live.mjs
```

脚本会启动一份隔离的 Cloudy，依次验证读控件、点击、中文输入、键盘、滚动、播放、暂停、跳转、拖动进度条、音量、右键菜单、截图、迷你窗口、桌面歌词，以及窗口隐藏和最小化时的读取、点击和截图，最后关闭这份 Cloudy。用环境变量 `CLOUDY_GO` 和 `CLOUDY_GOWORK` 指定 Go 和工作区文件。
