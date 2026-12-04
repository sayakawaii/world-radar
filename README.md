# World Radar

世界信息实时雷达：定时抓取 42 个国际新闻、财经、科技、机器人行业、贸易与海运和中国政策信息源，用 DeepSeek 去重、聚合、打分、定位，在黑客风格的世界地图上实时展示；高分事件通过 Bark 推送到 iPhone，有频率上限。支持多位读者，每人有自己的相关度、推送规则和推送通道。

单个 Go 二进制（前端已内嵌），SQLite 存储，无其他依赖。线上地址：<https://radar.sayakawaii.com/>

## 数据流

1. **抓取**（每 5 分钟）：RSS/Atom、华尔街见闻快讯（只取其自带重要度 ≥2 的条目）、USGS 5.8 级以上地震、东方财富南向资金。URL 去重，加标题相似度去重（英文按词、中文按字二元组，Jaccard ≥ 0.6）。超过 24 小时的条目只收录、不分级。
2. **分级**（每 90 秒，或抓到新条目后立即）：每批 15 条发给 DeepSeek，同时附上 48 小时内的进行中事件，让模型判断归入已有事件、并入本批前面的某条，或新建事件。输出中文标题和摘要、类别、重要度 1–5（对世界的重要性，所有读者共用）、每位读者各自的相关度 0–3、地点、市场影响、机制解读、事实还是观点、资金流向。经纬度用内置国家中心点表校验。每日 token 上限 150 万。
3. **推送**：每位读者分别判断。默认规则是重要度 5，或重要度 ≥4 且相关度 ≥2，才会推送。同一事件对同一读者只推一次，分数升级才再推。每天最多 6 条，间隔至少 20 分钟（5 分事件不受间隔限制），排队中的事件合并成一条。北京时间 23:00–07:30 只推 5 分事件。每天 08:00 推一条静默早报。读者可以单独覆盖任一项，比如 Stacyy：重要度 ≥3 且相关度 3 就推，每天最多 4 条，只在 10:00–22:00 推（`strict_quiet`，5 分事件也等），早报 10:00 按相关度排序。
4. **前端**：SSE 实时更新。地图上是事件点和资金流向弧线（过去 24 小时金额最大的 15 条，手机 8 条，同一起止地合并）。信息流可按分类、重要度筛选；右上角切换读者，“与我相关”和标签随之变化，相关度 3 的事件不受重要度筛选限制。推送里的链接带 `?u=<读者>`，打开即是该读者的视图。行情条来自 Yahoo Finance。

规则、读者和信息源都在 [`config/config.yaml`](config/config.yaml)；在服务器上用 `WORLDRADAR_CONFIG` 指向一份副本即可覆盖。

### 添加读者

在 `config.yaml` 的 `users` 里加一项：`id`（小写字母数字）、`name`、`profile`（让模型知道读者是谁）、`rubric`（相关度 3/2/1 各指什么）、`bark_env`（存放 Bark key 的环境变量名，如 `BARK_KEY_ALICE`），以及需要覆盖的 `push` 规则。把 key 写进 `.env` 后重新部署；`deploy.sh` 会把所有 `BARK_KEY_*` 带到服务器。新读者第二天才收到第一份早报。第一个读者拥有多读者之前的历史数据。每多一位读者，每批 token 大约多 15–20%。

## 开发

```bash
cp .env.example .env     # 填入 DEEPSEEK_API_KEY、BARK_KEY
make all                 # 前端 + 服务端
make run                 # http://localhost:8090
make dev                 # Vite 热更新（5174），API 代理到 8090
make check               # vet、gofmt、测试
```

如果本机访问外网要经过代理，在 `.env` 里设置 `HTTPS_PROXY` / `HTTP_PROXY`（支持 `socks5://`）。

## 部署

```bash
make release
./deploy/deploy.sh root@<host>       # SSH 需要走代理时，设置 SSH_PROXY 为 ProxyCommand
```

`install.sh` 是幂等的：停用 AgentCloud（只停不删）、创建 `worldradar` 用户和 `/var/lib/worldradar`、把 `.env` 里的密钥写进 `/etc/worldradar/env`（0600），然后替换二进制和 unit，并等待 `/healthz` 通过。unit 的内存上限是 200 MB（稳态约 25 MB），不碰 xray 和 hysteria。

HTTPS：把 `WORLDRADAR_PUBLIC_URL` 设为 `https://<域名>`，`install.sh` 会安装 Caddy，由 Caddy 占用 80/443、自动申请和续期 Let's Encrypt 证书，并反代到 `127.0.0.1:8090` 上的 World Radar；用裸 IP 访问仍走 HTTP。域名只需要一条指向服务器的 AAAA（或 A）记录，Cloudflare 上要设为 DNS only。

```bash
systemctl status worldradar
journalctl -u worldradar -f
curl -s localhost/api/stats
set -a; . /etc/worldradar/env; set +a; worldradar -test-push [-user stacyy]   # 发一条测试推送
```

恢复 AgentCloud：`systemctl disable --now worldradar && systemctl enable --now agentcloud`。

## API

| 路径 | 说明 |
| --- | --- |
| `GET /api/events?hours=48&min=2&rel=0&u=&category=&limit=200` | 事件列表；`rel` 按 `u` 指定读者的相关度筛选 |
| `GET /api/events/{id}` | 事件详情，含原始报道 |
| `GET /api/flows?hours=24&limit=15` | 合并后的资金弧线；`merge=0` 返回逐条资金事件 |
| `GET /api/markets` | 行情 |
| `GET /api/sources` | 信息源健康状态 |
| `GET /api/stats?u=` | 计数、token 用量、该读者今天的推送次数 |
| `GET /api/users` | 读者列表（只有 id 和名字） |
| `GET /api/stream` | SSE：`event.new`、`event.update`、`markets` |
