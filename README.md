# nexus-omp

给 [oh-my-pi](https://github.com/can1357/oh-my-pi)（`omp`）接入 **Nexus CLI** 的 Fireworks 模型与自动轮换的存储 key。

`nexus-omp` 只修改 omp 的配置，不保存任何 API key 明文：omp 每次启动 session 时调用 Nexus 自带的 `nexus-key-export.mjs`，从系统 keychain / 加密存储读取当前 key。因此之后重新 `nexus login`（或 key 轮换）后，下一个 omp session 自动使用新 key。

## 前置条件

- 已安装并登录 Nexus CLI（`nexus login`，或已经用 `nexus pi on` 配好 Pi）
- 已安装 omp（`omp --version` 可用）
- Node.js >= 22

## 安装

npm：

```bash
npm install -g nexus-omp
# 或者不全局安装
npx nexus-omp on
```

从 GitHub 安装（npm 已发布前，或不想用 npm registry）：

```bash
git clone https://github.com/gaoxiang89/nexus-omp.git
cd nexus-omp
npm install
npm link          # 全局提供 nexus-omp 命令
# 或者不全局安装，直接运行：
node bin/nexus-omp.mjs on
```

> npm 12 默认禁止 `npm install github:user/repo` / 远程 URL 形式的包（`EALLOWGIT` / `EALLOWREMOTE`），所以 GitHub 安装推荐用上面的 clone + `npm link`；发布到 npm registry 后直接用 `npm install -g nexus-omp` 即可。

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
  - 首次修改前生成备份 `models.yml.nexus-omp.bak`
- `config.yml`
  - 仅在 `--default` 或 `--model` 时修改 `modelRoles.default`
  - 修改前生成备份 `config.yml.nexus-omp.bak`
  - 原始默认值记录在 `.nexus-omp-state.json`，`off` 时恢复

`off` 只删除本工具管理的 `providers.nexus`（带 `nexus-key-export.mjs` 签名的 apiKey）和 `providers.fireworks` 的签名项，并恢复默认模型；不会碰其他配置。

## 重新登录 / 更新模型目录

- 重新 `nexus login` 后不需要重新运行 `nexus-omp on`：新 omp session 会自动读到新 key；正在运行的 omp session 需重启。
- `nexus logout` 后 omp 请求会失败并提示 `No Fireworks API key found. Run nexus login to sign in.`，重新登录后恢复。
- Nexus 目录更新后（`nexus login` 或 `nexus model list --refresh` 会刷新 `~/.nexus/catalog-cache.json`），重新运行一次 `nexus-omp on` 同步 `models.yml` 里的模型列表。
- 如果以后换了 Node 的安装路径，重新运行一次 `nexus-omp on` 刷新 apiKey 命令里的 Node 路径。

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

## 常见问题

**`stored key : ERROR — No Fireworks API key found`**  
先运行 `nexus login`。pi / claude 里可能仍存有旧的静态 key，但 omp 走的是 Nexus 存储的 key，需要存储里有可用 key。

**`Nexus catalog cache missing; run nexus model list once`**  
先运行一次 `nexus login`（或 `nexus model list` / `nexus pi on`）生成 `~/.nexus/catalog-cache.json`，再运行 `nexus-omp on`。没有 cache 时仍会注册 `auto`。

**想只保留 Nexus 模型，不出现 Fireworks 列表**  
默认行为就是这样：运行 `nexus-omp on` 即可；不要加 `--with-fireworks`。

**安全说明**  
本工具不会把 API key 写入 omp 配置文件；配置里只有读取 Nexus key store 的命令。`models.yml`/`config.yml` 备份文件不含 key。

## 开发

```bash
npm install
npm test
node bin/nexus-omp.mjs help
```

要求 Node.js >= 22。

## License

MIT
