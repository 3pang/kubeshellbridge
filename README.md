# KubeShellGate

KubeShellGate 是集群命令网关。
平台管理员在浏览器中执行 `kubectl` 命令和 `helm` 命令。
网页终端实时显示命令输出。
网关把每条命令写入审计库。

本文使用下面的名称。后文不使用其他名称。

| 名称 | 含义 |
| --- | --- |
| 网关 | KubeShellGate 进程 |
| 管理员 | 登录网关的用户 |
| 审计库 | 文件 `/data/kubeshellgate.db` |
| 会话 | 一次网页终端连接 |
| 命令 | 管理员在会话中输入的一行命令 |

## 1. 交付形态

网关以一个容器镜像交付。
集群中部署一个 Deployment。
Deployment 的副本数必须是 1。
审计库位于一个 PVC 上。
网关不连接其他外部服务。

镜像内包含网关、`kubectl` 和 `helm`。
容器以用户 `65532` 运行。
命令权限来自 ServiceAccount。
该 ServiceAccount 绑定 ClusterRole `cluster-admin`。

## 2. 源码结构

按下面的顺序读源码。
后一个包会调用前一个包。
`server` 不把业务规则写入 `store`。

1. 读 `cmd/kubeshellgate/main.go`。
2. 读 `internal/config`。
3. 读 `internal/store`。
4. 读 `internal/server/server.go`。
5. 读 `internal/auth`。
6. 读 `internal/server/handlers_terminal.go`。
7. 读 `internal/terminal`。
8. 读 `internal/audit`。
9. 读 `shell/shell-integration.bash`。
10. 读 `web/src/main.js`。

### 2.1 目录

```text
cmd/kubeshellgate/main.go          进程入口
internal/config/                   读取环境变量
internal/store/                    审计库
internal/auth/                     登录与 cookie
internal/audit/                    从命令文本解析命名空间
internal/terminal/                 PTY、标记解析、审计写入
internal/server/                   HTTP 与 WebSocket
web/embed.go                       把网页打进二进制
web/src/                           网页源码
web/static/                        浏览器实际加载的文件
shell/shell-integration.bash       会话启动脚本
deploy/manifests/                  YAML 部署文件
deploy/chart/                      Helm Chart
Dockerfile                         镜像构建文件
```

同目录中的 `*_test.go` 是该包的测试。
测试不参与运行。

### 2.2 启动

`main` 调用 `config.Load`。
`main` 调用 `store.Open`。
`store.Open` 创建目录，并打开 `kubeshellgate.db`。
`store.migrate` 建表。
`main` 调用 `store.BootstrapAdmin`。
`main` 调用 `server.New`。
`main` 监听 `LISTEN_ADDR`。
进程收到停止信号后，`main` 调用 `server.CloseSessions`。
`CloseSessions` 结束全部会话。
然后 `main` 关闭 HTTP 服务。

### 2.3 internal/config

文件是 `config.go`。
`Load` 读取第 10 节中的环境变量。
`Load` 返回 `Config`。
缺少时间值时，`Load` 使用默认值。
时间值小于或等于 0 时，进程退出。

### 2.4 internal/store

文件是 `store.go`。
本包是唯一访问审计库的包。
驱动是 `modernc.org/sqlite`。
连接使用 WAL。

审计库有 5 张表。

| 表 | 用途 |
| --- | --- |
| `users` | 管理员用户名和口令哈希 |
| `login_sessions` | 登录 cookie 的 SHA-256。表中不保存 cookie 原文 |
| `sessions` | 一次网页终端连接 |
| `commands` | 一条命令及其退出码 |
| `output_chunks` | 输出分片。`command_id` 为空的分片不属于某一条命令 |

`BootstrapAdmin` 只在 `users` 为空时插入管理员。
`CreateLogin` 生成 cookie 原文，并写入哈希。
`UserByToken` 用哈希查找管理员。
过期 cookie 视为未登录。
`OpenCommand` 在命令开始时插入一行。
`UpdateCommandText` 在命令尚未结束时写入命令文本。
`CloseCommand` 写入退出码和结束时间。
`AppendOutput` 按会话序号写入输出分片。
`ListCommands` 和 `ListSessions` 供审计页查询。
`WriteOutput` 按序号输出字节。
`max` 大于 0 时，`WriteOutput` 在达到上限后停止写出。

### 2.5 internal/auth

| 文件 | 用途 |
| --- | --- |
| `auth.go` | 校验口令，签发和注销 cookie |
| `errors.go` | `ErrDenied` 和 `ErrLimited` |

cookie 名是 `ksg_session`。
口令校验使用 bcrypt。
用户不存在时，`Login` 仍执行一次 bcrypt 比较。
同一用户名连续失败 30 次后，10 分钟内拒绝登录。
登录成功后，失败计数清零。

### 2.6 internal/server

| 文件 | 用途 |
| --- | --- |
| `server.go` | 路由、登录、静态文件、安全响应头 |
| `handlers_terminal.go` | WebSocket 会话 |
| `handlers_audit.go` | 审计查询 |

`New` 创建 `auth.Manager`。
`New` 从 `web.Static` 取出网页文件。
`Handler` 为每个响应加上安全响应头。

| 方法与路径 | 处理函数 | 作用 |
| --- | --- | --- |
| `GET /healthz` | `handleHealth` | 探测审计库。失败时返回 503 |
| `POST /api/login` | `handleLogin` | 登录并设置 cookie |
| `POST /api/logout` | `handleLogout` | 删除登录记录并清除 cookie |
| `GET /api/me` | `handleMe` | 返回当前管理员和集群名 |
| `GET /api/terminal` | `handleTerminal` | 升级为 WebSocket |
| `GET /api/audit/commands` | `handleListCommands` | 查询命令 |
| `GET /api/audit/commands/{id}/output` | `handleCommandOutput` | 返回一条命令的输出 |
| `GET /api/audit/sessions` | `handleListSessions` | 查询会话 |
| `GET /api/audit/sessions/{id}/output` | `handleSessionOutput` | 返回一次会话的全部输出 |
| `GET /` | `handleStatic` | 返回网页文件 |

除 `/healthz` 和静态文件外，接口要求有效 cookie。
`checkOrigin` 检查 WebSocket 的 `Origin`。
`ALLOWED_ORIGINS` 为空时，`Origin` 的主机必须等于请求主机。

`handleTerminal` 的步骤如下。

1. `currentUser` 确认管理员。
2. `terminal.Supported` 为 false 时，返回 501。
3. 把连接升级为 WebSocket。
4. `store.CreateSession` 写入会话。
5. `terminal.Start` 启动 bash。
6. 读循环把 PTY 字节交给 `Parser.Push`。
7. `Recorder.Apply` 写审计库，并返回要显示的字节。
8. 二进制帧写入 PTY。
9. 文本帧 `{"type":"resize"}` 改变终端尺寸。

键盘输入会调用 `Session.Touch`。
空闲计时只看键盘输入。
每 30 秒发送一次 WebSocket ping。
`finish` 只执行一次。
`finish` 关闭 PTY，结束未完成的命令，写入会话结束原因，然后关闭 WebSocket。

### 2.7 internal/terminal

| 文件 | 用途 |
| --- | --- |
| `session_linux.go` | 在 Linux 上分配 PTY 并启动 bash。仅 `linux` 构建标签编译 |
| `session_other.go` | 在其他系统上让 `Supported` 返回 false |
| `env.go` | 组装 bash 环境变量 |
| `parser.go` | 从 PTY 字节流中拆出命令标记 |
| `recorder.go` | 把标记变成审计库中的行 |

`Start` 执行 `/bin/bash --noprofile --rcfile <SHELL_RC> -i`。
bash 的工作目录是 `DATA_DIR/home/<管理员用户名>`。
`ShellEnv` 删除 `ADMIN_USERNAME` 和 `ADMIN_PASSWORD`。
`ShellEnv` 设置 `HOME`、`TERM` 和 `CLUSTER_NAME`。
`Close` 向进程组发送 `SIGHUP`。
200 毫秒后进程仍在运行时，`Close` 发送 `SIGKILL`。

`Parser.Push` 识别 `OSC 7633`。
普通终端控制序列仍发给浏览器。
`OSC 7633` 不发给浏览器。

| 标记 | `Piece` 类型 | 含义 |
| --- | --- | --- |
| `7633;C` | `PieceCommandStart` | 命令开始 |
| `7633;T;<base64>` | `PieceCommandText` | 命令文本 |
| `7633;D;<退出码>;<base64>` | `PieceCommandEnd` | 命令结束 |

`Recorder.Apply` 在命令开始时调用 `store.OpenCommand`。
`Recorder.Apply` 在收到命令文本时调用 `store.UpdateCommandText`。
`Recorder.Apply` 在命令结束时调用 `audit.CommandNamespace`。
退出码为 0 时，`Recorder` 更新当前命名空间。
`IsBookkeeping` 丢弃 bash 集成脚本自己的命令。
命令之间的输出写入 `output_chunks`，且 `command_id` 为空。

### 2.8 internal/audit

文件是 `namespace.go`。
`Tokenize` 按空格拆分命令。
`Tokenize` 保留引号和反斜杠内的字符。
`CommandNamespace` 只解析 `kubectl` 和 `helm`。
`--` 之后的参数不参与解析。
返回值 `recorded` 是本条命令的命名空间。
返回值 `next` 是下一条命令的当前命名空间。
只有 `kubectl config set-context --current --namespace=...` 会改变 `next`。

### 2.9 shell/shell-integration.bash

该文件是 bash 的 `--rcfile`。
`PS0` 在命令执行前输出 `7633;C`。
`DEBUG` trap 输出 `7633;T`。
`PROMPT_COMMAND` 在命令结束后输出 `7633;D`。
命令文本来自 bash history，并用 base64 编码。
子 shell 不输出这些标记。
脚本末尾加载 `kubectl` 和 `helm` 的补全。

### 2.10 web

`web/src/main.js` 是页面源码。
`web/src/main.css` 是页面样式源码。
`npm run build` 用 esbuild 生成 `web/static/app.js` 和 `web/static/app.css`。
`web/static/index.html` 引用这两个文件。
`web/embed.go` 在编译时嵌入 `web/static`。
运行中的网关不读取 `web/src`。

`main.js` 的页面流程如下。

1. `boot` 调用 `GET /api/me`。
2. 未登录时，`renderLogin` 显示登录表单。
3. `onLogin` 调用 `POST /api/login`。
4. `renderApp` 显示终端页和审计页。
5. `connect` 连接 `GET /api/terminal`。
6. 键盘输入以二进制帧发送。
7. 终端尺寸以文本帧发送。
8. `loadAudit` 调用审计接口。
9. `openCommand` 读取一条命令的输出。输出超过 2000000 字节时，页面提供下载链接。

终端组件是 `@xterm/xterm`。
尺寸适配组件是 `@xterm/addon-fit`。

### 2.11 部署文件与镜像

`deploy/manifests` 中的 YAML 与 `deploy/chart/templates` 描述同一组资源。
资源包括 Namespace、ServiceAccount、ClusterRoleBinding、Secret、ConfigMap、PVC、Deployment 和 Service。
Helm 另有可选的 Ingress。
`Dockerfile` 先编译网关二进制。
`Dockerfile` 再放入指定版本的 `kubectl` 和 `helm`。
这两个程序的架构由构建参数 `TARGETARCH` 决定，取值为 `amd64` 或 `arm64`。
最终镜像基于 `debian:bookworm-slim`。
镜像中的启动脚本路径是 `/opt/kubeshellgate/shell-integration.bash`。

## 3. 安全要求

**警告**

默认口令是 `changeme`。
发布 Service 之前，把默认口令改成实际口令。
网关以集群管理员权限执行命令。
只允许平台管理员登录。

## 4. 构建镜像

在项目根目录执行，并传入 `TARGETARCH`。
经典 builder 不会自动填这个参数。
参数为空时，`kubectl` 和 `helm` 的下载地址会返回 404。
取值与构建机一致：AMD/Intel 用 `amd64`，ARM 用 `arm64`。

AMD64：

```bash
docker build --build-arg TARGETARCH=amd64 -t 10.10.112.39:30080/library/kubeshellgate:1.0.0 .
```

ARM64：

```bash
docker build --build-arg TARGETARCH=arm64 -t 10.10.112.39:30080/library/kubeshellgate:1.0.0 .
```

把镜像放入集群可以拉取的镜像仓库。
部署前，把清单中的镜像名改成该仓库中的镜像名。

## 5. 用 YAML 部署

1. 打开 `deploy/manifests/03-secret.yaml`。
2. 把 `ADMIN_PASSWORD` 改成实际口令。
3. 打开 `deploy/manifests/06-deployment.yaml`。
4. 把 `image` 改成第 4 节构建的镜像名。
5. 执行：

```bash
kubectl apply -f deploy/manifests
kubectl -n kubeshellgate port-forward svc/kubeshellgate 8080:80
```

6. 在浏览器中打开 `http://127.0.0.1:8080`。

YAML 文件按文件名顺序生效。
不要改变文件名前缀的数字。

## 6. 用 Helm 部署

1. 打开 `deploy/chart/values.yaml`。
2. 把 `admin.password` 改成实际口令。
3. 把 `image.repository` 和 `image.tag` 改成实际镜像。
4. 执行：

```bash
helm upgrade --install kubeshellgate ./deploy/chart --namespace kubeshellgate --create-namespace
```

`replicaCount` 不是 `1` 时，Helm 拒绝安装。
需要 Ingress 时，把 `ingress.enabled` 设为 `true`。
使用 HTTPS 时，把 `cookieSecure` 设为 `true`。

打开页面：

Service 类型是 NodePort。
查看节点端口：

```bash
kubectl -n kubeshellgate get svc kubeshellgate
```

在浏览器中打开 `http://<节点 IP>:<nodePort>`。
需要固定端口时，把 `service.nodePort` 设为 `30000` 到 `32767` 之间的数字。

## 7. 管理员账号

账号保存在审计库的 `users` 表中。
`users` 表保存用户名和口令哈希。
`users` 表不保存明文口令。

第一次启动时，`users` 表为空。
网关读取环境变量 `ADMIN_USERNAME` 和 `ADMIN_PASSWORD`。
网关创建一名管理员。
`users` 表已有管理员时，网关忽略这两个环境变量。
此后修改 Secret 不会改变已有口令。

## 8. 会话

管理员打开终端页后，网关启动一个 bash 会话。
bash 可以执行 `kubectl` 和 `helm`。
命令输出经 WebSocket 返回浏览器。

出现下列任一情况时，网关结束会话并停止子进程：

1. 连续 30 分钟没有键盘输入。
2. 会话时长达到 8 小时。
3. 浏览器关闭页面或连接断开。
4. 管理员执行 `exit`。
5. 网关进程收到停止信号。

网关在结束会话前写入尚未落盘的输出。

## 9. 审计记录

每条命令保存下列数据：

| 字段 | 内容 |
| --- | --- |
| 用户 | 登录的管理员 |
| 集群 | 环境变量 `CLUSTER_NAME` |
| 命名空间 | 命令中的 `-n` 或 `--namespace`。命令未指定时，使用当前命名空间。未设置当前命名空间时，使用 `default`。`-A` 记录为 `*` |
| 命令 | 完整命令文本 |
| 输出 | 该命令的全部输出 |
| 退出码 | 命令的退出码。会话被回收时，退出码为空 |

`kubectl config set-context --current --namespace=<命名空间>` 成功后，后续命令使用新的当前命名空间。
该命令失败时，当前命名空间保持不变。

审计页可以按用户、命名空间和命令文本查询。
选择一条命令后，页面显示该命令的输出。

## 10. 配置

| 环境变量 | 默认值 | 作用 |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | 监听地址 |
| `DATA_DIR` | `/data` | 审计库和管理员主目录的位置 |
| `CLUSTER_NAME` | `in-cluster` | 写入审计记录的集群名 |
| `ADMIN_USERNAME` | 无 | 首次启动时的管理员用户名 |
| `ADMIN_PASSWORD` | 无 | 首次启动时的管理员口令 |
| `SESSION_IDLE_TIMEOUT` | `30m` | 无键盘输入的最长时间 |
| `SESSION_MAX_LIFETIME` | `8h` | 会话的最长时长 |
| `LOGIN_TTL` | `12h` | 登录 cookie 的有效时间 |
| `COOKIE_SECURE` | `false` | 使用 HTTPS 时设为 `true` |
| `SHELL_RC` | `/opt/kubeshellgate/shell-integration.bash` | 会话使用的 bash 启动文件 |
| `ALLOWED_ORIGINS` | 空 | 允许的 WebSocket 来源。空值表示只允许与请求主机相同的来源。多个来源用逗号分隔 |

`SESSION_IDLE_TIMEOUT`、`SESSION_MAX_LIFETIME` 和 `LOGIN_TTL` 必须大于 0。
时间格式使用 Go 的 duration，例如 `30m` 和 `8h`。

## 11. 在开发机上运行

交互终端只在 Linux 上可用。
在 Windows 上，网关可以完成登录和审计查询。
在 Windows 上，终端接口返回“交互终端需要 Linux”。

在 Linux 上执行：

```bash
export DATA_DIR=/tmp/kubeshellgate
export ADMIN_USERNAME=admin
export ADMIN_PASSWORD=<实际口令>
export CLUSTER_NAME=dev
export SHELL_RC=$PWD/shell/shell-integration.bash
go run ./cmd/kubeshellgate
```

然后在浏览器中打开 `http://127.0.0.1:8080`。

修改网页后，执行：

```bash
npm install
npm run build
```

执行测试：

```bash
go test ./...
```
