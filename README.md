<p align="center"><img src="web/icon.png" width="80" height="80" alt=""></p>
<h1 align="center">轻传 LanBeam</h1>
<p align="center"><strong>免安装 · 免解压 · 单文件小于 10 MB</strong><br>Windows 和 Ubuntu 电脑通过局域网直接互传文件与文件夹。</p>
<p align="center">
  <a href="https://4taotao8.github.io/LanBeam/">项目主页</a> ·
  <a href="https://github.com/4taotao8/LanBeam/releases/tag/v2.4.0">下载轻传 2.4</a> ·
  <a href="使用说明.md">使用说明</a> ·
  <a href="https://github.com/4taotao8/LanBeam/issues">反馈问题</a>
</p>

![轻传在 Ubuntu 和 Windows 之间传输文件的界面示例](docs/preview.png)

## 下载轻传 2.4

两台电脑各自下载对应的一个文件，打开轻传即可互传。无需安装 Go、Python 或额外的服务。不同系统、不同架构可以互传。

| 下载单文件 | 适用设备 | 下载大小 |
| --- | --- | ---: |
| [Windows x64](https://github.com/4taotao8/LanBeam/releases/download/v2.4.0/LanBeam-Windows-x64.exe) | Intel / AMD 的 Windows 10、11 电脑 | 9.0 MB |
| [Windows ARM64](https://github.com/4taotao8/LanBeam/releases/download/v2.4.0/LanBeam-Windows-ARM64.exe) | 骁龙等 ARM64 Windows 电脑 | 8.2 MB |
| [Ubuntu x64](https://github.com/4taotao8/LanBeam/releases/download/v2.4.0/LanBeam-Ubuntu-x64) | Intel / AMD 的 Ubuntu 22.04 及以上桌面电脑 | 8.4 MB |
| [Ubuntu ARM64](https://github.com/4taotao8/LanBeam/releases/download/v2.4.0/LanBeam-Ubuntu-ARM64) | Jetson Orin 等运行 Ubuntu 桌面的 AArch64 设备 | 7.7 MB |

**Windows**　双击下载的 `.exe` 文件。程序未做商业代码签名，系统可能提示发布者未知。可在「设置 → 系统 → 关于」查看系统类型。

**Ubuntu**　双击下载的程序。若无法直接运行，右键打开「属性 → 权限」，勾选「允许作为程序执行文件」。在终端运行 `uname -m`，显示 `x86_64` 选 x64，显示 `aarch64` 选 ARM64。Jetson Orin 请使用图形桌面。

[下载 SHA-256 校验清单](https://github.com/4taotao8/LanBeam/releases/download/v2.4.0/SHA256SUMS.txt) · [第三方声明](web/notices.txt)

## 开始互传

1. **找到对方**。在两台电脑上打开轻传，从「附近设备」中选中目标电脑。也可以手动添加对方界面上显示的地址和端口。
2. **发送文件**。拖入文件或整个文件夹，点击「发送」。双方核对六位码，接收端确认。保留文件夹层级和空目录，同名文件自动编号。
3. **查看进度**。「传输记录」显示速度和预计剩余时间。每个文件通过 SHA-256 校验后才会保存。

**后台传输**　最小化到系统托盘后可继续传输，隐藏窗口时会降低界面刷新频率。在「设置」里还可以开启登录桌面时自动启动，默认关闭。点击窗口的关闭按钮会退出程序。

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

在 Ubuntu 上准备 Go 1.25 或更高版本和 GCC。生成全部四个版本还需要交叉编译器。发布版在 Ubuntu x64 上用 Zig 0.13.0 的 `zig cc` 构建 Linux ARM64，目标为 `aarch64-linux-gnu.2.31`。也可使用 `aarch64-linux-gnu-gcc` 和对应 sysroot，注意它们决定了所需的 glibc 版本。

```bash
./build.sh
go test -buildvcs=false -race .
```

脚本会先运行本机测试，再生成四个单文件程序和 `dist/SHA256SUMS.txt`。首次构建需要下载 Go 依赖和图标工具。可用 `CC_AMD64`、`CC_ARM64` 分别指定对应的 Linux 编译器。两个 Linux 版本均保留原生窗口、拖放和托盘支持。主页是 `docs/` 下的静态文件。

### 2.4 验证范围

Ubuntu x64 在本机测试，Ubuntu ARM64 在 QEMU 用户态模拟环境中测试，包括与 x64 双向传输和主动下载。Windows x64 在 Wine 下运行测试，Windows ARM64 完成交叉编译和可执行文件格式检查。尚未在 Jetson Orin 和 Windows ARM64 实机上验证图形界面。
