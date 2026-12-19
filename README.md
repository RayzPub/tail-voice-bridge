# TailVoiceBridge

**用手机输入法说话，把文字送到 Windows 或 Mac 的光标处。** 支持局域网直连和 Tailscale，适合在终端、编辑器、Claude Code 或 Codex 里输入长段中英文需求。

Turn your phone's keyboard into a wireless dictation keyboard for Windows, WSL and macOS. Review text on your phone, then send it to the focused window over HTTPS and WebSocket.

<p align="center">
  <img src="mic-preview.png" width="32%" alt="手机首页，麦克风和独立 Enter 键">
  <img src="editor-preview.png" width="32%" alt="手机编辑页，确认文字后输入到电脑">
  <img src="confirm-preview.png" width="32%" alt="多行文本确认面板，显示目标程序和文本预览">
</p>

电脑无需麦克风。语音识别、纠错和润色由微信输入法等手机输入法完成，效果取决于输入法及其设置。网页无需录音权限，传输内容包括文本、控制事件和当前应用信息。手机输入法自身的云端处理受其隐私政策约束。

## macOS 13+（Intel 和 Apple Silicon）

1. 解压通用版 ZIP，将 `TailVoiceBridge.app` 拖到「应用程序」后打开。当前为开发测试版，没有 Apple Developer ID 签名或公证。若系统阻止打开，请核对来源或在自己的 Mac 上从源码构建。
2. 点击「辅助功能授权」，在「系统设置 → 隐私与安全性 → 辅助功能」中允许 TailVoiceBridge。系统询问本地网络访问时，按需要允许。程序使用前台窗口元数据检查焦点，不请求麦克风或录屏权限。
3. 在手机上扫描 Mac 窗口的二维码。用 Tailscale 时需要在 **Mac 本机** 配置下文的 Serve 路由，使用 Mac 自己的设备域名和配对码。每台电脑有独立的地址和授权。
4. 点进 Mac 文本编辑器，核对手机顶部的应用名，确认后发送。Mac 版会覆盖剪贴板并发送 `⌘V`。轻点独立 Enter 键立即发送回车，保留手机草稿。输入期间请勿切换窗口、按住修饰键或复制其他文字。
5. 菜单栏的波形图标可打开窗口、暂停输入或退出。可以单独勾选关闭窗口后继续运行和登录自启。授权及本地证书存于 `~/Library/Application Support/TailVoiceBridge/`，加密密钥存于登录钥匙串。重新签名的测试版可能需要重新确认钥匙串或辅助功能权限。

### 构建 Mac 通用版

安装 Go 1.25+，在项目根目录执行：

```sh
go run ./cmd/macbundle
```

输出 `dist/TailVoiceBridge.app` 和 `dist/TailVoiceBridge-macOS-universal.zip`。打包工具交叉编译 `darwin/amd64` 与 `darwin/arm64`，生成单个 Universal Mach-O 并保留 ZIP 中的可执行权限。在 macOS 上构建会运行系统 `codesign` 做本机临时签名；从 Windows 构建的原始产物需要在 Mac 上签名后再分发。GitHub Actions 的 macOS 工作流也会构建并校验临时签名。

WSM 测试可用其应用安装功能导入 ZIP。虚拟机内的局域网地址可能位于 NAT 后，手机未必可达。要从手机直接连接虚拟机，需先配置可达的虚拟网络或在虚拟机内使用 Tailscale。Windows 宿主的服务与 Mac 客户端分别运行。

## Windows 10/11 x64

需要 Windows 10/11 x64 和 Go 1.25 或更高版本。在项目根目录用 PowerShell 执行：

```powershell
go build -trimpath -ldflags "-H windowsgui -s -w" -o TailVoiceBridge.exe .
```

双击 `TailVoiceBridge.exe` 打开原生配对窗口。手机网页已嵌入程序，无需 CMD、桌面浏览器或 Node.js。选择下面一种连接方式即可。

## 桌面客户端与长期授权

- 「关闭或最小化时继续在系统托盘运行」默认勾选，设置会自动保存。取消勾选后，最小化会保留任务栏图标，关闭窗口则退出程序。点击托盘图标或再次双击 EXE 可打开管理窗口。右键菜单可暂停、恢复、撤销授权或彻底退出。
- 勾选「登录 Windows 时启动并隐藏到托盘」可在当前用户登录后自动启动。取消勾选即可关闭。程序使用 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 下的 `TailVoiceBridge` 项。移动 EXE 或修改启动参数后请重新勾选。
- v0.1 的电脑端授权只在内存中，升级到 v0.2 后需重新配对一次。之后可正常退出、重启和升级；在同一 Windows 用户、同一服务地址和同一手机浏览器或 PWA 下自动重连。退出不撤销授权，暂停状态会跨重启保留。
- 手机丢失、清除站点数据或需要更换手机时，请在电脑撤销授权。每个服务地址同时只授权一台手机。局域网模式的授权按端口保存，Tailscale 按域名及端口保存；切换模式前可先撤销旧授权。

### 方式一：Tailscale + 手机桌面应用

1. 在电脑和手机上登录同一 tailnet，启用 MagicDNS 和 HTTPS。电脑需安装 Tailscale CLI。先用 `tailscale serve status` 检查 HTTPS 端口 `9445` 未被占用。
2. 在电脑上配置仅对 tailnet 开放的 HTTPS 代理，然后启动程序：

   ```powershell
   tailscale serve --bg --https=9445 http://127.0.0.1:18765
   .\TailVoiceBridge.exe
   ```

3. 客户端检查默认安装目录下的 Tailscale CLI，发现上述 Serve 路由后仅监听回环地址。确认窗口显示「Tailscale」。手机打开窗口中显示的 `https://<设备域名>:9445/`。Android 在 Chrome 菜单选「安装应用」，iPhone 在 Safari 分享菜单选「添加到主屏幕」。
4. 从手机桌面启动应用，输入电脑窗口的 8 位配对码。也可直接扫码在浏览器中使用。二维码和配对码有效期 5 分钟，数字码最多尝试 5 次。如果浏览器已配对但桌面应用无法继承授权，请在电脑撤销授权，再在桌面应用输入新码。

Serve 路由在后台保留。停用该路由：`tailscale serve --https=9445 off`。不要将输入服务暴露到公网。自定义 Serve 配置可显式指定 `-listen 127.0.0.1:18765 -host <设备域名> -serve-port 9445`。

### 方式二：局域网直连

1. 未发现匹配的 Serve 路由时默认使用局域网。也可在退出已有实例后运行 `.\TailVoiceBridge.exe -lan`。
2. 手机和电脑连接同一可信网络。通过「切换地址」选择电脑的局域网 IPv4 地址，避开 `127.0.0.1` 和虚拟网卡。防火墙仅在可信专用网络放行 TCP 8765。
3. 手机扫码。默认复用自签名证书，地址集合变化或临近过期时会重新生成。请核对电脑窗口显示的 SHA-256 指纹。若手机无法核对或拒绝连接，请使用受信任的证书或上述 Tailscale 方式。

可指定监听地址、可解析的域名和匹配的 PEM 证书及私钥：

```powershell
.\TailVoiceBridge.exe -listen 192.168.1.20:8765 -host pc.example.org -cert pc.crt -key pc.key
```

## 第一次输入

1. 在电脑上打开记事本，点击空白编辑区，核对手机顶部的应用名。
2. 点击手机页面的麦克风图标唤起键盘，再点击输入法自带的语音按钮。浏览器无法直接启动微信输入法的录音。
3. 等待润色完成，点「输入到电脑」。未提交时点「收起」可保留当前页面中的草稿，刷新页面会丢失草稿。
4. 使用 WSL 时，先点进 Windows Terminal 的目标会话。轻点独立 Enter 键立即发送回车，可能执行终端中已有的命令。手机草稿会保留，不会一起发送。

## 安全与限制

- 配对设备可以向前台应用发送文字和按键。只授权个人设备，勿分享二维码或配对码。电脑使用当前用户的 Windows DPAPI 加密保存授权、已处理序号、暂停状态及自动生成的局域网证书私钥，文件位于 `%LOCALAPPDATA%\TailVoiceBridge`。不会持久化输入正文。DPAPI 不能防止同一 Windows 用户下的恶意程序读取凭据。
- 手机凭证存于浏览器 `localStorage`，清除数据或使用无痕窗口会影响重连。PWA 缓存静态资源，输入需要网络。连接中断时不会自动重发；结果未知时先检查电脑。
- 焦点检查依据顶层窗口句柄和进程 ID，无法区分同一窗口内的标签页、分屏和输入框。输入时请勿切换焦点。Windows 权限隔离可能阻止向管理员窗口输入。
- 短文本使用 Win32 Unicode 输入。Windows Terminal 使用 `Ctrl+Shift+V`；传统控制台、超过 384 个 UTF-8 字节或含换行、制表符的内容使用剪贴板粘贴。**粘贴会覆盖系统剪贴板，内容可能进入剪贴板历史或云同步。**
- 终端可能将换行解释为执行命令。保留多行粘贴警告，先审核文本。服务端确认事件已发送，不保证目标程序已接收。不同输入法、终端快捷键和移动浏览器的行为仍需真机验证。

## 开发

- `main.go`：静态资源、HTTPS/WSS、配对与消息去重。
- `input_windows.go`：Windows 焦点检查、剪贴板和 `SendInput`。
- `desktop_windows.go`、`startup_windows.go`：原生窗口、托盘、登录启动与 Serve 检测。
- `desktop_darwin.go`、`input_darwin.go`、`startup_darwin.go`：AppKit 窗口与菜单栏、Core Graphics 输入、登录项。
- `storage.go`、`credentials_windows.go`、`credentials_darwin.go`：授权持久化与各平台的凭据保护。
- `web/`：手机 PWA。修改资源后需要重新构建 EXE。

```powershell
go mod verify
go vet ./...
go test -v ./...
```

测试使用模拟输入检查窗口变化和重复提交，另有实际 TLS WebSocket 和 DPAPI 测试。退出已有客户端后，可设置 `$env:TVB_GUI_TEST=(Resolve-Path .\TailVoiceBridge.exe).Path`，再运行 `go test -count=1 -run TestDesktopLifecycle`，测试原生窗口、后台运行和再次启动。不会向开发者正在使用的窗口注入测试文字。

## 许可证

[MIT](LICENSE)。本项目独立开发，与 Tailscale 及提及的输入法、开发工具厂商无隶属关系。
