# 案件长期记忆

本案对话采用“最近10条完整上下文 + 较早的关键原话摘录”。原始聊天仍保存在案件存储，PowerContext 1.6.3 使用独立本地 SQLite 保存可重建的记忆投影。没有外部向量数据库，也不需要新增 Embedding 或记忆提取模型密钥。

## 数据流与边界

1. 后端完成账号和案件归属校验，保存当前用户消息。
2. 使用 `hergis.case.<caseID>` 幂等创建独立 Scope；只保存 Server 返回的真实 Scope ID，不接受浏览器或模型指定 Scope。
3. 增量摘录本案用户原话，保留原消息编号和系统记录时间。简短回答可附上上一轮问题作为问答语境，问题不能作为用户陈述；不保存助手推测或凭据内容。
4. 一个 Scope 保存一个 `topic-memory` Artifact。`detail` 是带检查点的 `hergis.case-memory.v1` 文档；使用 ETag 条件更新。读取后再次核对原消息及摘录。
5. 回答前选取较早的记忆，与最近10条消息一起提供给现有模型。输出校验同时参考可追溯的旧用户陈述。

首次打开已有案件时会从原始消息补建记忆。紧急止损回复不等待记忆服务；其已保存的原话会在下次普通咨询时补入。服务故障时从原始聊天构建相同的有界上下文，恢复后重试持久化。

后续陈述和更正按原消息顺序排列，模型提示明确要求最新更正优先，并区分不同付款事项。旧陈述保留为历史记录，不被描述为当前状态；这不等于自动核实了用户陈述。

## 范围与容量

- 每个案件保存最多256条摘录，每条最多200字符；长句分段而非直接丢弃尾部。
- 保留最早16条摘录作为起始信息，其余按反诈相关性和新近程度保留。
- 每次补入最多24条旧摘录、总计4000字符；包含最早8条，并按当前问题的中文二元词和业务词筛选其他摘录。
- 最近10条对话保持现有每条600字符的限制，当前消息保持现有2000字符限制。
- 使用原话摘录和关键词检索，没有开启向量语义检索；不能保证无限轮后记住所有细节。完整原始聊天仍可用于报告和核对。
- 记忆库只有本机监听，不经过 Nginx 暴露给浏览器。Scope 是分区；实际用户权限仍由 Go 后端执行。

## 本地运行

Python 3.12 / Linux，项目根目录执行：

```bash
python3 -m venv .venv-memory
.venv-memory/bin/pip install -r deploy/powercontext-requirements.txt
```

指定独立的 SQLite 文件启动服务：

```bash
POWERCONTEXT_SERVER_DATABASE_URL=sqlite+aiosqlite:////绝对路径/hergis-memory.db \
POWERCONTEXT_SERVER_HTTP_HOST=127.0.0.1 \
POWERCONTEXT_SERVER_HTTP_PORT=18083 \
POWERCONTEXT_SERVER_ACCESS_MODE=disabled \
.venv-memory/bin/powercontext server run --no-env-file
```

在后端 `.env` 配置 `SHIELDAGENT_MEMORY_URL=http://127.0.0.1:18083`，重启后端。`SHIELDAGENT_MEMORY_TOKEN` 仅在独立配置了服务端认证时填写；默认本机模式留空。`/healthz` 的 `memory_configured` 只表示已启用配置，不能替代记忆服务健康检查。

## 服务器部署

已有 Hergis 服务和 Python 3.12、pip，项目根目录执行：

```bash
sudo bash deploy/install-memory.sh
```

脚本仅安装依赖、配置和独立的 `hergis-memory.service`，不切换现有后端。依赖版本固定在 `deploy/powercontext-requirements.txt`；需要镜像时由环境配置 `PIP_INDEX_URL`。

服务数据库为 `/var/lib/hergis-memory/runtime.db`，权限由 systemd `StateDirectoryMode=0700` 和 `UMask=0077` 限制。配置为 `/etc/hergis/powercontext.env`，监听 `127.0.0.1:18083`。

备份 `/etc/hergis/server.env` 后，将 `SHIELDAGENT_MEMORY_URL=http://127.0.0.1:18083` 写入该配置，按照 `deploy/README.md` 升级后端并重启。后台记忆服务不需要模型凭据。

检查：

```bash
systemctl is-active hergis-memory.service hergis.service
curl --noproxy '*' -fsS http://127.0.0.1:18083/health/live
curl --noproxy '*' -fsS http://127.0.0.1:8082/healthz
```

停用时清空 `SHIELDAGENT_MEMORY_URL` 并重启后端。案件原始记录保留；记忆库可从这些记录重新生成。备份数据库应使用 SQLite 在线备份接口，或停止记忆服务后同时保留数据库及存在的 WAL 文件，不要仅复制运行中的主数据库。

## 验证

```bash
cd backend
GOTOOLCHAIN=go1.25.0 go test ./...
GOTOOLCHAIN=go1.25.0 go test -race ./internal/casememory ./internal/httpapi
HERGIS_TEST_MEMORY_URL=http://127.0.0.1:18083 GOTOOLCHAIN=go1.25.0 \
  go test ./internal/casememory -run TestLivePowerContextSQLite -count=1
```

自动化用例覆盖350轮后的首轮信息、用户更正、伪造或跨案件来源、助手猜测隔离、长句尾部信息、凭据排除、记忆故障时的回复和事实校验。真实 SQLite 用例可在重启同一记忆服务后再次运行，用于核验跨进程持久化；使用独立测试数据库，不要在生产库运行。

真实模型验收使用 `TestLiveModelRemembersAndCorrectsAfterFortyTurns`：人工构造40轮已保存历史后调用模型，核对第一轮的金额与城市；加入更正，再构造40轮历史后第二次调用，核对采用更新后的金额与城市。这里只发送两次实际模型请求，其余历史是合成记录，不代表连续执行了80次真实模型回复。设置 `HERGIS_TEST_LIVE_MODEL=1`、`HERGIS_TEST_MODEL_ENV` 指向现有模型配置文件，以及指向独立测试库的 `HERGIS_TEST_MEMORY_URL` 后运行该测试。
