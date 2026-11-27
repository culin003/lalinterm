# Lalinterm Linux 安装说明

本压缩包为免安装版本，解压后自行配置即可，不会修改系统目录。

## 运行依赖

需要系统已安装 GTK 4 与 WebKitGTK 6.0：

| 发行版 | 安装命令 |
| --- | --- |
| Debian / Ubuntu 24.04+ | `sudo apt install libgtk-4-1 libwebkitgtk-6.0-4` |
| Fedora / RHEL / Rocky | `sudo dnf install gtk4 webkitgtk6.0` |
| Arch Linux / Manjaro | `sudo pacman -S gtk4 webkitgtk-6.0` |

## 启动自检

`lalinterm` 是静态启动器，运行前会检查 GTK 4 / WebKitGTK 6.0 是否可加载。
缺少依赖时不会静默退出，而是弹出系统对话框（zenity / kdialog / xmessage，
都不可用时写入 stderr），直接给出对应发行版的安装命令。

`lalinterm` 与 `lalinterm.bin` 必须位于同一目录：前者负责检查，后者是程序本体。

## 安装

1. 解压压缩包：

   ```bash
   tar -xzf lalinterm-*.tar.gz
   cd lalinterm-*/
   ```

2. 将启动器与主程序一起放入 `PATH`（二选一）：

   ```bash
   # 仅当前用户
   install -Dm755 -t ~/.local/bin lalinterm lalinterm.bin

   # 全系统（需要 sudo）
   sudo install -Dm755 -t /usr/local/bin lalinterm lalinterm.bin
   ```

3. 可选：注册桌面菜单项和图标：

   ```bash
   install -Dm644 lalinterm.desktop ~/.local/share/applications/lalinterm.desktop
   install -Dm644 lalinterm.png ~/.local/share/icons/hicolor/128x128/apps/lalinterm.png
   update-desktop-database ~/.local/share/applications 2>/dev/null || true
   ```

4. 启动：

   ```bash
   lalinterm
   ```

## 校验

压缩包旁提供了 `.sha256` 文件，可在同一目录下执行：

```bash
sha256sum -c lalinterm-*.tar.gz.sha256
```
