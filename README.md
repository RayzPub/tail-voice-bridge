# TailVoiceBridge

**用手机输入法说话，把文字送到 Windows 光标处。** 支持局域网直连和 Tailscale，适合在 Windows Terminal 里给 WSL、Claude Code 或 Codex 输入长段中英文需求。

Turn your phone's keyboard into a wireless dictation keyboard for Windows and WSL. Review text on your phone, then send it to the focused window over HTTPS and WebSocket.

<p align="center">
  <img src="mic-preview.png" width="32%" alt="手机首页，麦克风和独立 Enter 键">
  <img src="editor-preview.png" width="32%" alt="手机编辑页，确认文字后输入到电脑">
  <img src="confirm-preview.png" width="32%" alt="多行文本确认面板，显示目标程序和文本预览">
</p>

电脑无需麦克风。语音识别、纠错和润色由微信输入法等手机输入法完成，效果取决于输入法及其设置。网页无需录音权限，传输内容包括文本、控制事件和当前应用信息。手机输入法自身的云端处理受其隐私政策约束。

## 从源码运行

需要 Windows 10/11 x64 和 Go 1.25 或更高版本。在项目根目录用 PowerShell 执行：

```powershell
go build -trimpath -ldflags "-s -w" -o TailVoiceBridge.exe .
```

手机网页和管理页已嵌入 EXE，无需 Node.js。选择下面一种连接方式即可。

### 方式一：Tailscale + 手机桌面应用

1. 在电脑和手机上登录同一 tailnet，启用 MagicDNS 和 HTTPS。电脑需安装 Tailscale CLI。先用 `tailscale serve status` 检查 HTTPS 端口 `9445` 未被占用。
2. 在电脑上配置仅对 tailnet 开放的 HTTPS 代理，然后启动程序：

   ```powershell
   tailscale serve --bg --https=9445 http://127.0.0.1:18765
   .\Start-Tailscale.cmd
   ```

3. 启动脚本读取本机的 Tailscale 域名，程序仅监听回环地址。手机打开 `tailscale serve status` 中对应的 `https://<设备域名>:9445/`。Android 在 Chrome 菜单选「安装应用」，iPhone 在 Safari 分享菜单选「添加到主屏幕」。
4. 从手机桌面启动应用，输入电脑管理页的 8 位配对码。也可直接扫码在浏览器中使用。二维码和配对码有效期 5 分钟，数字码最多尝试 5 次。如果浏览器已配对但桌面应用无法继承授权，请在电脑撤销授权，再在桌面应用输入新码。

Serve 路由在后台保留。重启电脑后再次运行 `Start-Tailscale.cmd` 即可。停用该路由：`tailscale serve --https=9445 off`。不要将输入服务暴露到公网。

### 方式二：局域网直连

1. 双击 `TailVoiceBridge.exe`，保持控制台打开。若管理页未自动打开，将控制台中的私有链接复制到本机浏览器。
2. 手机和电脑连接同一可信网络。在管理页选择电脑的局域网 IPv4 地址，避开 `127.0.0.1` 和虚拟网卡。防火墙仅在可信专用网络放行 TCP 8765。
3. 手机扫码。默认每次启动生成新的自签名证书，请核对管理页显示的 SHA-256 指纹。若手机无法核对或拒绝连接，请使用受信任的证书或上述 Tailscale 方式。

可指定监听地址、可解析的域名和匹配的 PEM 证书及私钥：

```powershell
.\TailVoiceBridge.exe -listen 192.168.1.20:8765 -host pc.example.org -cert pc.crt -key pc.key
```

## 第一次输入

1. 在电脑上打开记事本，点击空白编辑区，核对手机顶部的应用名。
2. 点击手机页面的麦克风图标唤起键盘，再点击输入法自带的语音按钮。浏览器无法直接启动微信输入法的录音。
3. 等待润色完成，点「输入到电脑」。未提交时点「收起」可保留当前页面中的草稿，刷新页面会丢失草稿。
4. 使用 WSL 时，先点进 Windows Terminal 的目标会话。独立的 Enter 键会请求确认，只发送回车，不会连同手机草稿一起发送。

## 安全与限制

- 配对设备可以向前台应用发送文字和按键。只授权个人设备，勿分享管理链接、二维码或配对码。每个进程只允许一台手机。管理页可撤销授权；退出程序会使配对失效。只关闭管理网页不会停止服务。
- `*.ts.net` 下的会话凭证存于浏览器 `localStorage`，其他地址使用 `sessionStorage`。PWA 缓存静态资源，输入需要网络。连接中断时不会自动重发；结果未知时先检查电脑。
- 焦点检查依据顶层窗口句柄和进程 ID，无法区分同一窗口内的标签页、分屏和输入框。输入时请勿切换焦点。Windows 权限隔离可能阻止向管理员窗口输入。
- 短文本使用 Win32 Unicode 输入。Windows Terminal 使用 `Ctrl+Shift+V`；传统控制台、超过 384 个 UTF-8 字节或含换行、制表符的内容使用剪贴板粘贴。**粘贴会覆盖系统剪贴板，内容可能进入剪贴板历史或云同步。**
- 终端可能将换行解释为执行命令。保留多行粘贴警告，先审核文本。服务端确认事件已发送，不保证目标程序已接收。不同输入法、终端快捷键和移动浏览器的行为仍需真机验证。

## 开发

- `main.go`：静态资源、HTTPS/WSS、配对与消息去重。
- `input_windows.go`：Windows 焦点检查、剪贴板和 `SendInput`。
- `web/`：手机 PWA 和本机管理页。修改资源后需要重新构建 EXE。

```powershell
go mod verify
go vet ./...
go test -v ./...
```

测试使用模拟输入检查窗口变化和重复提交，另有实际 TLS WebSocket 测试。不会向开发者正在使用的窗口注入测试文字。

## 许可证

[MIT](LICENSE)。本项目独立开发，与 Tailscale 及提及的输入法、开发工具厂商无隶属关系。
