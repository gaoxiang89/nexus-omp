# nexus-omp

给 [oh-my-pi](https://github.com/can1357/oh-my-pi)（`omp`）接入 **Nexus CLI** 的 Fireworks 模型与自动轮换的存储 key。

`nexus-omp` 只修改 omp 的配置，不保存任何 API key 明文：omp 每次启动 session 时调用 Nexus 自带的 `nexus-key-export.mjs`，从系统 keychain / 加密存储读取当前 key。因此之后重新 `nexus login`（或 key 轮换）后，下一个 omp session 自动使用新 key。

- 提供 Go 编写的单文件可执行程序（Windows / macOS / Linux，约 3 MB），通过 GitHub Release 发布
- 把 Nexus 账号目录（`auto` + 全部 serverless 模型）注册为 omp 的 `nexus` provider
- 默认关闭 omp 内置 Fireworks 列表，选择器只保留 Nexus 模型（`--with-fireworks` 可恢复）
- 不修改其他 provider，支持备份、状态查看和 `off` 一键恢复
- 可重复执行，模型列表随 `~/.nexus/catalog-cache.json` 更新

> 说明：可执行文件本身不再需要 Node 才能启动，但 Nexus 的 key 导出脚本（`nexus-key-export.mjs`）和 omp 调用它仍然依赖 Node.js；而 Nexus CLI 本身也要求 Node.js >= 22，所以环境前提不变。

## 前置条件

- 已安装并登录 Nexus CLI（`nexus login`，或已经用 `nexus pi on` 配好 Pi）
- 已安装 omp（`omp --version` 可用）
- Node.js >= 22

## 安装

### Windows 11 / PowerShell（推荐）

在 PowerShell 里用 `irm` 安装（自动识别 x64 / ARM64，下载最新 Release 的 `nexus-omp.exe`，校验 `SHA256SUMS`，必要时加入用户 PATH）：

```powershell
irm https://github.com/gaoxiang89/nexus-omp/releases/latest/download/install.ps1 | iex
```

然后配置 omp：

```powershell
nexus-omp on --default
nexus-omp status
```

如果当前 PowerShell 还没识别 `nexus-omp`，重开一个终端，或先执行 `$env:Path = "$HOME\.local\bin;$env:Path"`。

也可直接下载 `nexus-omp-windows-amd64.exe`（ARM64 用 `nexus-omp-windows-arm64.exe`）放到 PATH 里的目录：<https://github.com/gaoxiang89/nexus-omp/releases/latest>。

高级用法（指定版本或安装目录）：

```powershell
& ([scriptblock]::Create((irm https://github.com/gaoxiang89/nexus-omp/releases/latest/download/install.ps1))) -Version v0.1.1 -InstallDir C:\Tools\nexus-omp
```

### curl 安装（Linux / macOS / Windows Git Bash）

```bash
# 自动下载 GitHub Release 里对应平台的二进制（失败则回退到单文件 JS）
curl -fsSL https://github.com/gaoxiang89/nexus-omp/releases/latest/download/install.sh | sh

# 安装并直接配置 omp
curl -fsSL https://github.com/gaoxiang89/nexus-omp/releases/latest/download/install.sh | sh -s -- on --default

# 然后即可使用
nexus-omp on --default
nexus-omp status
```

脚本会从最新 GitHub Release 下载匹配平台的二进制（验证 `SHA256SUMS`）：
`nexus-omp-windows-amd64.exe`、`nexus-omp-windows-arm64.exe`、`nexus-omp-linux-amd64`、`nexus-omp-linux-arm64`、`nexus-omp-darwin-amd64`、`nexus-omp-darwin-arm64`。如果还没有 Release 或平台不匹配，会自动回退下载单文件 `nexus-omp.mjs`（需要 Node 运行）。

也可以直接下载 Release 页面里的文件：<https://github.com/gaoxiang89/nexus-omp/releases/latest>。

如果 `~/.local/bin` 不在 PATH，脚本会提示加入 PATH：

```bash
export PATH="$HOME/.local/bin:$PATH"
```

单文件 JS（bundle 版，自带 `yaml`，需要 Node 运行）：

```bash
curl -fsSL https://github.com/gaoxiang89/nexus-omp/releases/latest/download/nexus-omp.mjs -o ~/.local/bin/nexus-omp.mjs
chmod +x ~/.local/bin/nexus-omp.mjs
node ~/.local/bin/nexus-omp.mjs on --default
```

PowerShell 单文件 JS 方式（没有 Release 二进制可用时）：

```powershell
New-Item -ItemType Directory -Force "$HOME\.local\bin" | Out-Null
Invoke-WebRequest https://github.com/gaoxiang89/nexus-omp/releases/latest/download/nexus-omp.mjs -OutFile "$HOME\.local\bin\nexus-omp.mjs"
node "$HOME\.local\bin\nexus-omp.mjs" on --default
```

> Release 二进制和 bundle 版 `nexus-omp.mjs` 都自带 `yaml` 解析，不依赖 Nexus 的 node_modules；仍需要本机已安装 Nexus CLI（以及 Node 来执行它的 key 导出脚本）。本地 `sh install.sh` 若没有先 `npm run build`，会安装仓库里的 `bin/nexus-omp.mjs` 并回退使用 Nexus 的 `yaml` 依赖。

### 本地安装（已 clone 仓库）

```bash
git clone https://github.com/gaoxiang89/nexus-omp.git
cd nexus-omp

# 方式一：用 Go 本地构建二进制（推荐，约 3 MB）
go build -trimpath -ldflags="-s -w" -o nexus-omp .
# Windows: go build -trimpath -ldflags="-s -w" -o nexus-omp.exe .
# 把生成的 nexus-omp / nexus-omp.exe 放到 PATH 或直接运行：./nexus-omp on --default

# 方式二：安装到 ~/.local/bin（JS 单文件，不需要 npm install）
sh install.sh
nexus-omp on --default

# 方式三：直接用仓库里的脚本运行
node bin/nexus-omp.mjs on --default

# 方式四：用 npm 链接为全局命令
npm install
npm link
nexus-omp on --default
```

### npm 安装（发布到 npm registry 后）

```bash
npm install -g nexus-omp
# 或者不全局安装
npx nexus-omp on --default
```

> npm 12 默认禁止 `npm install github:user/repo` / 远程 URL 形式的包（`EALLOWGIT` / `EALLOWREMOTE`），因此未发布 npm 时请用上面的 curl 或本地安装方式。

## 使用

```bash
# 将 omp 接入 Nexus（默认会移除 omp 的 fireworks provider，选择器里只保留 nexus 模型）
nexus-omp on

# 同时把默认模型设为 nexus/auto（原默认值会被记录，off 时恢复）
nexus-omp on --default

# 指定默认模型
nexus-omp on --model nexus/glm-5p4

# 查看接入状态和当前 Key 是否可用
nexus-omp status

# 取消接入，恢复之前的默认模型
nexus-omp off
```

然后在 omp 中选择模型：

```bash
omp --model nexus/auto
omp --model nexus/glm-5p4
omp --model nexus/glm-latest
```

`omp models nexus` 会列出 Nexus 目录中的全部模型（当前账号目录里的 `auto` + serverless 模型，包括 router / latest / ultrafast 等）。

## 它修改了哪些文件

只改 `~/.omp/agent/` 下的两个文件（Windows 为 `C:\Users\<user>\.omp\agent\`）：

- `models.yml`
  - 写入/更新 `providers.nexus`：
    - `baseUrl: https://api.fireworks.ai/inference/v1`
    - `api: openai-completions`
    - `apiKey: '!node "<node>" "<nexus>/bin/nexus-key-export.mjs" --home "<home>" key export --stored-only'`
    - `models`: `auto`（Nexus Auto）+ 从 `~/.nexus/catalog-cache.json` 读取的全部 Nexus serverless 模型（短 id、显示名、context、maxTokens、价格、输入模态）
  - 默认**不写** `providers.fireworks`，并且会移除本工具之前写入的 `providers.fireworks` 的 `apiKey`/headers（空 provider 会删除），这样 omp 不会显示内置 Fireworks 列表
  - 需要 omp 内置 Fireworks 目录（例如 `gpt-oss`、`flux` 等不在 Nexus 目录里的模型）时加 `--with-fireworks`
  - 其他 provider（`magpie`、`stencil` 等）以及用户自己配置的 `fireworks`（不是本工具写入的）不会被改动
  - 第一次修改前生成备份 `models.yml.nexus-omp.bak`（之后重跑不会覆盖该备份）
- `config.yml`
  - 仅在 `--default` 或 `--model` 时修改 `modelRoles.default`
  - 第一次修改前生成备份 `config.yml.nexus-omp.bak`
  - 原始默认值记录在 `.nexus-omp-state.json`，`off` 时恢复

`off` 只删除本工具管理的 `providers.nexus`（带 `nexus-key-export.mjs` 签名的 apiKey）和 `providers.fireworks` 的签名项，并恢复默认模型；不会碰其他配置。

## 重新登录

- 重新 `nexus login` 后不需要重新运行 `nexus-omp on`：新 omp session 会自动读到新 key；正在运行的 omp session 需重启。
- `nexus logout` 后 omp 请求会失败并提示 `No Fireworks API key found. Run nexus login to sign in.`，重新登录后恢复。
- `nexus-omp on` 在没有可用 key 时仍会写入配置并给出提示，等 `nexus login` 后即可生效。
- 如果以后换了 Node 的安装路径，重新运行一次 `nexus-omp on` 刷新 apiKey 命令里的 Node 路径。

## 更新模型目录

`nexus-omp` 生成的模型列表是运行 `on` 那一刻的快照。Nexus 发布或下架模型后：

```bash
# 1. 刷新 Nexus 的模型目录缓存
nexus login                 # 重新登录也会刷新
# 或（已登录时）
nexus model list --refresh

# 2. 重新生成 omp 的 models.yml
nexus-omp on

# 3. 验证
omp models nexus
```

重新执行 `on` 时：

- `providers.nexus.models` 按当前 `~/.nexus/catalog-cache.json` 重新生成：新模型加入，被下架的模型移除，之前生成的旧条目被替换，不会重复累积
- 用户自己手工添加在 `providers.nexus.models`、且从未由本工具生成的模型会保留（除非与新的 catalog id 冲突）
- 不带 `--default`/`--model` 时不会改 `config.yml` 的默认模型；如果默认模型正好是已被下架的 `nexus/<id>`，需要手动切回：
  ```bash
  nexus-omp on --default        # 默认改回 nexus/auto
  # 或
  nexus-omp on --model nexus/glm-5p4
  ```
- `nexus/auto` 背后是服务端路由，Nexus 发布新模型后 `auto` 自动可能用上，无需改 omp 配置；要在选择器里直接选新模型才需要重新 `on`
- 正在运行的 omp session 不会热加载 `models.yml`，需开新 session
- 如果 `~/.nexus/catalog-cache.json` 缺失，`on` 会退回只注册 `auto` 并打印 `catalog cache missing` 提示

## 选项

| 选项 | 说明 |
| --- | --- |
| `--default` | 把 `modelRoles.default` 设为 `nexus/auto` |
| `--model <ref>` | 设置默认模型并隐含 `--default`，如 `nexus/glm-5p4` |
| `--with-fireworks` / `--no-fireworks` | 保留/移除 omp 内置 `fireworks` provider（默认移除） |
| `--home <dir>` | 覆盖用户目录（默认当前用户 home） |
| `--omp-dir <dir>` | 覆盖 omp agent 目录（默认 `$PI_CODING_AGENT_DIR` 或 `~/.omp/agent`） |
| `--nexus-dir <dir>` | 覆盖 Nexus setup-cli 目录（默认 `~/.nexus/cli/packages/setup-cli`） |
| `--version` | 打印版本 |
| `help` | 显示帮助 |

`install.sh` 支持环境变量 `NEXUS_OMP_BIN_DIR`（安装目录，默认 `~/.local/bin`）、`NEXUS_OMP_REF`（下载分支/标签，默认 `main`）、`NEXUS_OMP_BASE_URL`（自定义下载地址）。

## 常见问题

**`stored key : ERROR — No Fireworks API key found`**  
先运行 `nexus login`。pi / claude 里可能仍存有旧的静态 key，但 omp 走的是 Nexus 存储的 key，需要存储里有可用 key。

**`Nexus catalog cache missing; run nexus model list once`**  
先运行一次 `nexus login`（或 `nexus model list` / `nexus pi on`）生成 `~/.nexus/catalog-cache.json`，再运行 `nexus-omp on`。没有 cache 时仍会注册 `auto`。

**想只保留 Nexus 模型，不出现 Fireworks 列表**  
默认行为就是这样：运行 `nexus-omp on` 即可；不要加 `--with-fireworks`。

**Nexus 出了新模型，但 `omp models nexus` 里没有**  
先刷新 Nexus 目录缓存（`nexus login` 或 `nexus model list --refresh`），再重新运行 `nexus-omp on`；然后重启 omp session。

**默认模型提示找不到**  
如果之前默认是 `nexus/<old-model>` 且该模型已被 Nexus 下架，运行 `nexus-omp on --default`（或 `--model nexus/auto`）切回可用模型。

**安全说明**  
本工具不会把 API key 写入 omp 配置文件；配置里只有读取 Nexus key store 的命令。`models.yml`/`config.yml` 备份文件不含 key。

## 升级 / 卸载

```bash
# 升级（npm 发布后）
npm install -g nexus-omp@latest

# 卸载前先恢复 omp 配置
nexus-omp off
npm uninstall -g nexus-omp
```

## 开发

仓库包含两套等价实现：
- `bin/nexus-omp.mjs`：npm / 单文件 JS 版本（Node >= 22）
- `main.go` / `yaml.go` / `catalog.go`：Go 版本（发布用单文件可执行程序）

```bash
# JS 测试与单文件 bundle
npm install
npm test
npm run build

# Go 测试与本地构建
go test ./...
go build -trimpath -ldflags="-s -w" -o nexus-omp .

# 交叉编译全部 Release 平台（在 Linux/macOS 或 Git Bash 中）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/nexus-omp-linux-amd64 .
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/nexus-omp-windows-amd64.exe .
```

GitHub Actions workflow `.github/workflows/release.yml` 会在推送 `v*` tag 时构建 6 个平台二进制 + `nexus-omp.mjs` bundle + `SHA256SUMS`，并创建/更新 GitHub Release。

要求 Node.js >= 22（JS 版本）；构建 Go 版本需要 Go >= 1.22。

## License

MIT
