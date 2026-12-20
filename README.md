# TailVoiceBridge

**用手机把实时语音流直传到电脑麦克风，或用手机输入法将文字中转到 Windows / Mac 光标处。** 支持局域网直连和 Tailscale，适合微信语音输入、语音会议以及在终端、编辑器、Claude Code 或 Codex 里输入长段中英文需求。

Turn your phone into either a low-latency wireless microphone (streaming PCM audio directly into a PC virtual mic like VB-Cable) or a wireless dictation keyboard for Windows, WSL and macOS.

**0.7.0 版：双模式切换（语音直传 / 文字中转），Windows & macOS 全平台支持。**
- **语音直传（Windows & macOS）**：点一下网页麦克风即可开启持续串流（再次点击关闭，手机放桌上即可解放双手配合电脑键盘操作）。通过 Web Audio（`AudioWorklet`）+ WebSocket 二进制帧将 16-bit PCM 语音流实时写入虚拟声卡（Windows 自动锁定 **VB-Cable** `CABLE Input`，macOS 自动锁定 **BlackHole 2ch** / **VB-Cable**；未安装虚拟声卡时明确拦截提示，绝不误公放到扬声器）。在微信电脑版或系统录音设备中选择对应虚拟麦克风（Windows 选 `CABLE Output`，macOS 选 `BlackHole 2ch`），即可直接收音。
- **文字中转（Windows & macOS）**：草稿留在手机网页中，点「确认发送」后才写入电脑，Enter 单独确认。适合用微信输入法等手机输入法润色长文本后再上屏。

> 升级前请保留重要草稿，更新电脑客户端后重新打开手机网页。请勿用于密码、密钥等敏感信息。使用「语音直传」模式时浏览器会请求一次麦克风权限；使用「文字中转」模式时网页无需录音权限。

## 界面预览

| 语音直传 · 待机 | 语音直传 · 串流中 | 文字中转 · 编辑草稿 | 文字中转 · 换行确认 |
| :---: | :---: | :---: | :---: |
| ![语音直传待机](mic-preview.png) | ![语音直传串流中](stream-preview.png) | ![文字中转草稿](editor-preview.png) | ![多行确认弹窗](confirm-preview.png) |

## macOS 13+（Intel 和 Apple Silicon）

1. 解压通用版 ZIP，将 `TailVoiceBridge.app` 拖到「应用程序」后打开。当前为开发测试版，没有 Apple Developer ID 签名或公证。若系统阻止打开，请核对来源或在自己的 Mac 上从源码构建。
2. 点击「辅助功能授权」，在「系统设置 → 隐私与安全性 → 辅助功能」中允许 TailVoiceBridge。系统询问本地网络访问时，按需要允许。程序使用前台窗口元数据检查焦点，不请求麦克风或录屏权限。
3. 在手机上扫描 Mac 窗口的二维码。用 Tailscale 时需要在 **Mac 本机** 配置下文的 Serve 路由，使用 Mac 自己的设备域名和配对码。每台电脑有独立的地址和授权。
4. 点进 Mac 文本编辑器，在手机编辑后点「确认发送」。整段粘贴会覆盖剪贴板并发送 `⌘V`。
5. 菜单栏的波形图标可打开窗口、暂停输入或退出。可以单独勾选关闭窗口后继续运行和登录自启。授权及本地证书存于 `~/Library/Application Support/TailVoiceBridge/`，加密密钥存于登录钥匙串。重新签名的测试版可能需要重新确认钥匙串或辅助功能权限。

### 构建 Mac 通用版

安装 Go 1.25+，在项目根目录执行：

```sh
go run ./cmd/macbundle
```

输出到 `dist/macos/`，包含 `TailVoiceBridge.app` 和通用版 ZIP。Intel 和 Apple Silicon 的中间文件在打包后自动清理。macOS 构建会用 `codesign` 临时签名，生成 `TailVoiceBridge-macOS-universal.zip`。跨平台构建生成 `TailVoiceBridge-macOS-universal-unsigned.zip`，请在 Mac 上签名后再分发。GitHub Actions 的 macOS 工作流也会构建并校验临时签名。

WSM 测试可用其应用安装功能导入 ZIP。虚拟机内的局域网地址可能位于 NAT 后，手机未必可达。要从手机直接连接虚拟机，需先配置可达的虚拟网络或在虚拟机内使用 Tailscale。Windows 宿主的服务与 Mac 客户端分别运行。

## Windows 10/11 x64

需要 Windows 10/11 x64 和 Go 1.25 或更高版本。在项目根目录用 PowerShell 执行：

```powershell
go build -trimpath -ldflags "-H windowsgui -s -w" -o dist/windows/TailVoiceBridge.exe .
```

双击 `dist\windows\TailVoiceBridge.exe` 打开原生配对窗口。重新构建前请先退出托盘中的客户端。手机网页已嵌入程序，无需 CMD、桌面浏览器或 Node.js。选择下面一种连接方式即可。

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
   .\dist\windows\TailVoiceBridge.exe
   ```

3. 客户端检查默认安装目录下的 Tailscale CLI，发现上述 Serve 路由后仅监听回环地址。确认窗口显示「Tailscale」。手机打开窗口中显示的 `https://<设备域名>:9445/`。Android 在 Chrome 菜单选「安装应用」，iPhone 在 Safari 分享菜单选「添加到主屏幕」。
4. 从手机桌面启动应用，输入电脑窗口的 8 位配对码。也可直接扫码在浏览器中使用。二维码和配对码有效期 5 分钟，数字码最多尝试 5 次。如果浏览器已配对但桌面应用无法继承授权，请在电脑撤销授权，再在桌面应用输入新码。

Serve 路由在后台保留。停用该路由：`tailscale serve --https=9445 off`。不要将输入服务暴露到公网。自定义 Serve 配置可显式指定 `-listen 127.0.0.1:18765 -host <设备域名> -serve-port 9445`。

### 方式二：局域网直连

1. 未发现匹配的 Serve 路由时默认使用局域网。也可在退出已有实例后运行 `.\dist\windows\TailVoiceBridge.exe -lan`。
2. 手机和电脑连接同一可信网络。通过「切换地址」选择电脑的局域网 IPv4 地址，避开 `127.0.0.1` 和虚拟网卡。防火墙仅在可信专用网络放行 TCP 8765。
3. 手机扫码。默认复用自签名证书，地址集合变化或临近过期时会重新生成。请核对电脑窗口显示的 SHA-256 指纹。若手机无法核对或拒绝连接，请使用受信任的证书或上述 Tailscale 方式。

可指定监听地址、可解析的域名和匹配的 PEM 证书及私钥：

```powershell
.\dist\windows\TailVoiceBridge.exe -listen 192.168.1.20:8765 -host pc.example.org -cert pc.crt -key pc.key
```

## 使用方式

### 方式 A：语音直传（Windows / macOS 虚拟麦克风，适合微信语音输入 / 语音会议）

操作系统不允许普通应用无驱动伪造麦克风，语音直传需要安装免费的虚拟声卡驱动：
- **Windows**：安装 **VB-Audio Virtual Cable**（安装完成后建议重启一次）。驱动提供 `CABLE Input`（播放入口）与 `CABLE Output`（麦克风出口）。
- **macOS**：安装 **BlackHole 2ch**（`brew install blackhole-2ch` 或官网安装包；也支持 VB-Cable for Mac / Loopback）。

使用步骤：

1. 启动桌面客户端，窗口会自动检测并锁定虚拟声卡（Windows 自动锁定 `CABLE Input`，macOS 自动锁定 `BlackHole 2ch`），显示「虚拟麦克风：已就绪」。未检测到虚拟声卡时会自动拦截直传并提示，不会误公放到电脑扬声器。
2. 在**微信电脑版 → 设置 → 音频 / 语音设备**（或系统录音默认设备）中，将麦克风设为 **`CABLE Output`**（Windows）或 **`BlackHole 2ch`**（macOS）。
3. 手机打开网页并切换到「语音直传」，首次点击麦克风允许录音权限后即开始实时串流；再次点击即可静音关闭，同一页面内重复开关无需反复授权。

### 方式 B：文字中转（Windows / macOS 通用）

1. 在电脑上打开目标编辑框（如记事本、编辑器或终端），核对手机顶部的应用名。
2. 手机网页切换到「文字中转」，点击麦克风图标唤起手机键盘，再使用输入法自带语音按钮口述并编辑草稿。
3. 检查草稿与目标窗口，点「确认发送」。文字含换行或制表符时会弹出二次确认。手机键盘的换行键只编辑草稿。
4. 如需在电脑上回车，点「Enter ↵」再点「确认回车」。这会单独按一次 Enter，手机上的草稿保持不变。
5. 收起保留草稿，刷新网页会丢失草稿。断线后不会自动重发，结果未知时先检查电脑。

## 安全与限制

配对前请阅读[安全使用与问题报告](SECURITY.md)。请勿在公开 Issue 中上传配对二维码、配对码或浏览器存储内容。

- 配对设备可以向电脑发送文字和回车。只授权个人设备，勿分享二维码或配对码。电脑使用当前用户的 Windows DPAPI 加密保存授权、已处理序号、暂停状态及自动生成的局域网证书私钥，文件位于 `%LOCALAPPDATA%\TailVoiceBridge`。不会持久化输入正文。DPAPI 不能防止同一 Windows 用户下的恶意程序读取凭据。
- 手机凭证存于浏览器 `localStorage`，清除数据或使用无痕窗口会影响重连。PWA 缓存静态资源，输入需要网络。
- 焦点检查依据顶层窗口句柄和进程 ID，无法区分同一窗口内的标签页、分屏和输入框。输入时请勿切换焦点。Windows 权限隔离可能阻止向管理员窗口输入。
- Windows Terminal 使用 `Ctrl+Shift+V`；传统控制台、超过 384 个 UTF-8 字节或含换行、制表符的内容使用剪贴板粘贴。其他 Windows 短文本使用 Unicode 键盘事件。**粘贴会覆盖系统剪贴板，内容可能进入剪贴板历史或云同步。**
- 终端可能将换行解释为执行命令。保留多行粘贴警告，先审核文本。服务端确认事件已发送，不保证目标程序已接收。不同输入法、终端快捷键和移动浏览器的行为仍需真机验证。

## 开发

- `main.go`：静态资源、HTTPS/WSS（文本控制帧 + 二进制音频帧）、配对与消息去重。
- `audio.go`、`audio_windows.go`、`audio_darwin.go`：虚拟麦克风自动识别，Windows `winmm.dll` 与 macOS `CoreAudio` / `AudioToolbox`（`AudioQueue`）低延迟 PCM 音频输出。
- `input_windows.go`：Windows 焦点检查、剪贴板和 `SendInput`。
- `desktop_windows.go`、`startup_windows.go`：原生窗口、托盘、登录启动与 Serve 检测。
- `desktop_darwin.go`、`input_darwin.go`、`startup_darwin.go`：AppKit 窗口与菜单栏、Core Graphics 输入、登录项。
- `storage.go`、`credentials_windows.go`、`credentials_darwin.go`：授权持久化与各平台的凭据保护。
- `web/`：手机 PWA（含 `audio-worklet.js` 实时 PCM 采集器）。修改资源后需要重新构建 EXE。

```powershell
go mod verify
go vet ./...
go test -v ./...
```

测试使用模拟输入检查窗口变化和重复提交，另有实际 TLS WebSocket 和 DPAPI 测试。退出已有客户端后，可设置 `$env:TVB_GUI_TEST=(Resolve-Path .\dist\windows\TailVoiceBridge.exe).Path`，再运行 `go test -count=1 -run TestDesktopLifecycle`，测试原生窗口、后台运行和再次启动。不会向开发者正在使用的窗口注入测试文字。

## 许可证

[MIT](LICENSE)。本项目独立开发，与 Tailscale 及提及的输入法、开发工具厂商无隶属关系。
