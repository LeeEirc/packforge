# PackForge
### Build Offline Software Bundles

在 Debian systemd 宿主机上，以 `systemd-nspawn` 制作 Debian 离线 DEB 包集合的 Web 服务。

## 运行前提

服务必须以 root 在 Debian Linux 主机上运行，并安装：

```sh
apt-get install systemd-container debootstrap qemu-user-static
```

跨架构任务要求已安装相应 QEMU static binary，并启用 binfmt。服务默认监听 `0.0.0.0:8005`，没有认证；只应在可信网络中部署。

## 启动

```sh
# Linux amd64 and arm64 release binaries
make build

# Build and start the current-platform binary in the background.
make start DATA_DIR=/var/lib/packforge LISTEN=0.0.0.0:8005
make status
make logs
make stop
```

`make build-amd64` 和 `make build-arm64` 可单独构建目标架构；产物分别位于 `dist/packforge-linux-amd64` 与 `dist/packforge-linux-arm64`。`make start` 的日志和 PID 位于 `run/`。

可选环境变量：

- `PACKFORGE_MEMORY_MAX`：每个构建容器的 systemd `MemoryMax`，默认 `2G`。
- `PACKFORGE_CPU_QUOTA`：每个构建容器的 systemd `CPUQuota`，默认 `100%`。
- `PACKFORGE_SKIP_PREREQ_CHECK=1`：仅供本地开发跳过 Linux/root/命令检查，不应用于生产。

Job 数据、构建日志、诊断目录和成功产物都会写入 `$PACKFORGE_DATA_DIR/jobs/<job-id>/`。下载完成后会立即清理本次构建的 `rootfs`，避免保留大型容器文件系统；成功产物和失败日志仍会保留。产物名为 `yymmddHHMMSS-debian-<suite>-<arch>.tar.gz`，例如 `260623153045-debian-trixie-amd64.tar.gz`；tar 内顶层目录使用相同标识。数据目录所在文件系统或项目配额应提供所需的磁盘上限。

成功产物解压后，进入 `job-<id>/` 并以 root 执行：

```sh
./install_debs.sh
```

Debian 产物包含根目录级别的 `Packages`、`Packages.gz` 和 `install-packages.txt`，它们构成指向 `debs/` 的本地 APT 仓库。`debootstrap` rootfs 仅作为 systemd-nspawn 中的隔离下载运行时；构建时 APT 使用空的 dpkg 状态解析用户填写的包名（包括虚拟包 provider），因此会下载请求包的完整必需依赖闭包，而不会把构建 rootfs 已安装的基础包当作目标机前提。安装脚本在临时目录创建只指向该仓库的 `file://` 源，并将 APT 的配置、lists、cache 和锁全部重定向到该临时目录；脚本不读取或修改 `/etc/apt`，并且下载功能被显式禁用。因此 APT 只能安装压缩包内 `debs/` 描述的离线包，不会联网。安装前会校验 `ID=debian` 和 `VERSION_CODENAME` 与任务 suite 一致；为处理同一 suite 内的版本差异，安装允许必要的离线包降级。

制作阶段默认下载指定包及其 `Pre-Depends`、`Depends`，不下载 `Recommends`，以缩小离线包并加快下载。需要推荐包时，请将其包名显式加入任务表单。
