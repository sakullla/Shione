# 汐音使用指南

第一次使用建议在一台机器上启动 Web 工作台。单机模式自带本地测试后端，浏览器登录即可提交节点并下载报告。你需要准备一个自己可用的节点或订阅，以及一个能从该节点出口访问的检测目标。

## 下载安装

在 [GitHub Releases](https://github.com/sakullla/Shione/releases) 选择版本，下载与你的系统和处理器匹配的包，以及同一版本的 `SHA256SUMS`。Intel 和 AMD 的 64 位处理器选 `amd64`，Apple 芯片和其他 64 位 ARM 设备选 `arm64`。macOS 的包名使用 `darwin`。

Linux x86-64 示例。先核对摘要，显示 `OK` 后解压。

```sh
grep '  tideecho-linux-amd64.tar.gz$' SHA256SUMS | sha256sum -c -
tar -xzf tideecho-linux-amd64.tar.gz
cd tideecho-linux-amd64
./tideecho -version
cp deploy/config.web.example.yaml config.yaml
```

在 macOS 上将文件名和目录换成对应的 `darwin` 包，使用 `shasum -a 256 -c -` 校验。Windows x64 可用 PowerShell，确认以下两条命令显示的 SHA-256 相同后再解压。

```powershell
Get-FileHash .\tideecho-windows-amd64.zip -Algorithm SHA256
Select-String '  tideecho-windows-amd64.zip$' .\SHA256SUMS
Expand-Archive .\tideecho-windows-amd64.zip .
cd tideecho-windows-amd64
.\tideecho.exe -version
Copy-Item .\deploy\config.web.example.yaml .\config.yaml
```

也可以从源码构建，Go 版本见仓库的 `go.mod`。在仓库根目录运行 `go build -o tideecho ./cmd/tideecho`，Windows 将输出文件名设为 `tideecho.exe`，然后复制同一份 Web 配置样例。

## 启动 Web 工作台

### Docker Compose

在安装了 Docker Compose 的机器上，新建一个部署目录，下载同一版的 Compose 文件和配置样例。以下命令拉取支持 Linux amd64 和 arm64 的完整镜像，包含 Shione、Web 工作台、报告字体、CA 证书和 Chromium。

```sh
mkdir shione && cd shione
export SHIONE_TAG=v0.2.2
curl -fLO "https://github.com/sakullla/Shione/releases/download/$SHIONE_TAG/compose.yaml"
curl -fL "https://github.com/sakullla/Shione/releases/download/$SHIONE_TAG/config.docker.example.yaml" -o config.yaml
printf 'SHIONE_TAG=%s\n' "$SHIONE_TAG" > .env
docker compose pull
docker compose run --rm shione -config /etc/shione/config.yaml -check-config
docker compose run --rm shione -config /etc/shione/config.yaml -init-admin admin
docker compose up -d
```

浏览器打开 `http://127.0.0.1:8080/`。`SHIONE_PORT` 设置宿主机端口，`SHIONE_CONFIG` 指向宿主机配置。容器以 UID 10001 运行，配置只读挂载，数据库保存在 `shione-data` 卷。本机后端的测速目标可参照 `deploy/config.web.example.yaml`。

升级前停服务并备份数据卷和配置。将 `.env` 中的 `SHIONE_TAG` 改为目标标签，在新的 shell 中运行 `docker compose pull` 和 `docker compose up -d`。将标签设为 `latest` 会在下次拉取时使用最新稳定版。自行构建时，在源码目录运行 `docker build -t ghcr.io/sakullla/shione:local .`，再用 `SHIONE_TAG=local docker compose up -d --pull never` 启动。

### 沿用 koipy 的测速后端

在 Shione 的 `config.yaml` 顶层加入 `koipy_config: /etc/shione/koipy.yaml`。将旧配置作为第二个只读文件挂载，例如在同目录创建 `compose.override.yaml`：

```yaml
services:
  shione:
    volumes:
      - ./koipy.yaml:/etc/shione/koipy.yaml:ro
```

将旧配置的副本放在 `./koipy.yaml`，或把挂载左侧替换为原文件的绝对路径。也可以仅保留其中的 `slaveConfig.slaves`。私有 CA 和客户端证书按配置的相对目录挂载。需要 Telegram 时，在 Shione 配置中填写自己的 `telegram.token` 和管理员；远端启用了 Bot 白名单时须允许该 Bot ID。只运行旧后端可使用 `role: control`。

执行 `docker compose run --rm shione -config /etc/shione/config.yaml -check-slaves` 可以发送签名探针检查正向后端。反向后端需要从远端主动回连。将旧配置的 `reverseListen` 端口发布到宿主机，把远端服务的回连地址指向该监听器。对公网开放时配置 `reverseTLS`、证书和私钥。调整配置后执行 `docker compose up -d --force-recreate`。

Web「新建测试」和 Telegram 常规测试的后端选择器使用旧配置的 `comment` 显示名称，ID 为 `koipy-<原 ID>`。支持下载、TCP/HTTP 延迟，以及配置了上传目标的 API 3 后端的上传。旧协议不返回精确字节账单；有硬字节额度或单节点流量上限时需要能精确计量的 Shione worker。

私聊发送 `/invite`，再发订阅或节点 YAML 即开始一次下载测速。在已开通的群里回复受邀成员并发 `/invite`，对方在 15 分钟内点「私聊测速」提交配置即可。任务自动使用群归属，在原话题更新进度并自动发送报告图片。超出照片限制时发送 PNG 文件。若群启用私密详情或成员白名单，话题仅显示摘要，授权成员可点「私聊看原图」。群后端授权仍然生效。

### 直接运行发行包

1. 编辑解压目录中的 `config.yaml`。保留 `role: standalone`、`control.api_auth.mode: session` 和后端 ID `local-1`。将 `targets` 中 `purpose: latency` 的 URL 改为节点出口能访问的实际 HTTP(S) 服务。示例中的 `127.0.0.1:8081/ping` 是占位地址，通过远端节点访问时指向对方的回环地址。
2. 在解压目录执行以下命令，校验配置并创建首个管理员。按终端提示设置密码，输入时字符不会回显。Windows 将 `./tideecho` 换成 `.\tideecho.exe`。

   ```sh
   ./tideecho -config config.yaml -check-config
   ./tideecho -config config.yaml -init-admin admin
   ./tideecho -config config.yaml
   ```

3. 保持进程运行，在本机浏览器打开 `http://127.0.0.1:8080/`，使用刚创建的账号登录。可在「管理」中创建其他用户并授予测试权限。再次启动只需运行最后一条命令。需要对外提供工作台时，为控制端配置 HTTPS，或通过提供 HTTPS 的反向代理访问。

## 完成第一次测试

1. 在「新建测试」粘贴订阅地址、节点分享链接，或上传包含 `proxies` 列表的 Mihomo/ClashMeta YAML 文件。
2. 预览导入结果，核对有效节点数量。首次可只保留一个节点，选自定义检测中的「TCP 延迟」，后端选 `local-1`。该项测量经节点连接到配置目标所需的时间。
3. 核对归属、检测项和预计用量，确认提交。在「任务历史」查看进度，完成后打开报告，按节点查看延迟和失败原因，或下载 PNG 图片与 JSON 结果。
4. 要测上下行带宽，在执行后端增加 `purpose: download` 或 `purpose: upload` 的目标并重启。下载 URL 应返回测试内容，上传 URL 应接受 HTTP POST。用 `size_bytes` 设置该方向的字节上限，在任务预览中再次核对预算。

| 遇到的情况 | 可以检查的地方 |
| --- | --- |
| 能登录，无法提交测试 | 请管理员核对账号的测试授权、可用后端和剩余额度。 |
| 节点导入后为空 | 检查订阅能否从控制端获取、原生 YAML 是否包含 `proxies`、筛选条件是否排除了全部节点。 |
| 检测项显示不可用 | 检查所选执行后端的检测目标和能力。异地后端从自己的配置读取目标。 |
| 后端在线，但延迟测试失败 | 在报告中查看该项的具体原因，分别核对节点凭据和出口到目标的连通性。 |

## 其他入口和部署方式

- **异地测试**。在执行机器复制 `deploy/config.backend.example.yaml`，配置后端 ID、监听地址、token 和检测目标。仅使用 worker HTTP 服务时，将样例的 `compat.enabled` 设为 `false`。在控制机器复制 `deploy/config.control.example.yaml`，将 `backends` 中的 ID、地址和 token 与执行机器对齐，替换样例凭据。两端分别用自己的配置校验并启动。通过公网连接时使用 HTTPS。
- **Telegram**。在控制端配置 `telegram.token` 并重启。在机器人私聊发送 `/start`，按提示导入、选择后端、核对预算并提交。测试权限由实例管理员授予。
- **HTTP API**。需要自动化提交时，可使用 bearer 配置，将 token 映射到有测试权限的用户。预览、创建任务和取回结果的请求示例见 [README 的 HTTP API 章节](../README.md#使用-http-api)。

## 升级和恢复

停止进程后，备份 `config.yaml`、整个 `data_dir`，以及放在自定义路径上的 `control.db_path` 数据库。异地后端也要保留它自己的 `data_dir/worker-state/`。这些文件包含凭据或任务数据，应限制访问。

在原工作目录中替换程序，使用原配置运行 `-check-config` 后启动。相对数据路径会受到启动目录影响。登录后，从「任务历史」打开一份旧报告核对。需要回退时，停止新版，恢复同一备份时间点的程序、配置和数据。

## 维护者发布版本

在 GitHub Actions 的 **Release** 工作流选择 **Run workflow**，可先对选定分支执行全量 Go 测试并试打六个平台包，在运行页面下载 artifacts。正式发布时，将形如 `v1.2.3` 的标签推送到包含该工作流的提交。测试和所有打包任务成功后，工作流创建 GitHub Release，上传六个压缩包及 `SHA256SUMS`。形如 `v1.2.3-rc.1` 的标签会标记为预发布。
