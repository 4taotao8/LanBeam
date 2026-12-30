<p align="center"><img src="web/icon.png" width="80" height="80" alt=""></p>
<h1 align="center">轻传 LanBeam</h1>
<p align="center">在同一个局域网里，让 Windows 和 Ubuntu 电脑直接互传文件和文件夹。</p>
<p align="center">
  <a href="https://4taotao8.github.io/LanBeam/">项目主页</a> ·
  <a href="https://github.com/4taotao8/LanBeam/releases/tag/v2.3.0">下载轻传 2.3</a> ·
  <a href="使用说明.md">使用说明</a> ·
  <a href="https://github.com/4taotao8/LanBeam/issues">反馈问题</a>
</p>

![轻传在 Ubuntu 和 Windows 之间传输文件的界面示例](docs/preview.png)

## 下载轻传 2.3

两台电脑各下载对应系统的版本，保持轻传运行。无需安装 Go 或 Python，也不用注册账号。

| 系统 | 下载 | 启动 |
| --- | --- | --- |
| Windows 10 / 11 x64 | [直接下载 .exe](https://github.com/4taotao8/LanBeam/releases/download/v2.3.0/LanBeam-Windows-x64.exe) · [完整压缩包 .zip](https://github.com/4taotao8/LanBeam/releases/download/v2.3.0/LanBeam-Windows-x64.zip) | 双击运行，程序未做商业代码签名 |
| Ubuntu 22.04 及以上桌面版 x64 | [下载 .tar.gz](https://github.com/4taotao8/LanBeam/releases/download/v2.3.0/LanBeam-Ubuntu-x64.tar.gz) | 解压后双击，必要时在文件属性中允许执行 |

[下载 SHA-256 校验清单](https://github.com/4taotao8/LanBeam/releases/download/v2.3.0/SHA256SUMS.txt) · [第三方声明](web/notices.txt)

## 开始互传

1. **找到对方**。在两台电脑上打开轻传，从「附近设备」中选中目标电脑。也可以手动添加对方界面上显示的地址和端口。
2. **发送文件**。拖入文件或整个文件夹，点击「发送」。双方核对六位码，接收端确认。保留文件夹层级和空目录，同名文件自动编号。
3. **查看进度**。「传输记录」显示速度和预计剩余时间。每个文件通过 SHA-256 校验后才会保存。

**2.3 新增**　最小化到系统托盘后可继续传输。在「设置」里还可以开启登录桌面时自动启动，默认关闭。点击窗口的关闭按钮会退出程序。

## 常用电脑之间的共享

单击「配对设备」，两边分别选择要共享的文件夹。配对记录随设备证书保存，IP 地址变化后仍能识别对方。

- **直接发送**　选中对方后拖入文件，点击「选择目录」，浏览对方授权的文件夹，点击「发送到这里」。
- **主动下载**　在「接收文件」里点击「从对方下载」，勾选文件或整个文件夹，选择本机保存位置。两端需使用 2.2 或更高版本。

> [!IMPORTANT]
> 发送和下载共用授权。受信任的设备可以直接在共享目录中新增文件、浏览并下载已有文件。建议只开放专用文件夹。可在「信任设备」中调整或撤销授权。从 2.1 或更早版本升级前，请检查已授权的整盘或用户主目录。

<details>
<summary>查看从对方下载的界面示例</summary>

<img src="docs/download.png" alt="从对方的共享目录选择文件和文件夹" width="500">

</details>

## 网络与隐私

- 轻传通过 TLS 1.3 在设备间直连传输文件清单和内容。运行时会在局域网公告设备名、系统类型、端口和设备证书指纹。
- 自动发现使用 UDP 47832，默认传输端口为 TCP 47832。两台电脑需要处于可互通的 IPv4 局域网。当前版本未提供公网中继或内网穿透，校园网和访客网络的设备隔离可能阻止连接。
- 请保管好设备的身份文件 `device.pem`，不要分享给其他人或复制到另一台设备。更多信息见[使用说明](使用说明.md)。

## 从源码构建

在 Ubuntu x86-64 上准备 Go 1.25 或更高版本、GCC、zip 和 tar，然后在项目根目录执行以下命令。

```bash
./build.sh
go test -buildvcs=false -race .
```

构建脚本会先运行测试，再将 Windows 和 Ubuntu 程序、压缩包及校验清单写入 `dist/`。首次构建需要下载 Go 依赖和图标工具。主页是 `docs/` 下的静态文件。
