package classify

import (
	"fmt"
	"strings"
	"time"

	"github.com/sayakawaii/world-radar/internal/model"
)

const systemPrompt = `你是一个全球情报分析员，为一位读者筛选和分级新闻。读者背景：在上海工作的网络设备工程师，正在做 AI 算力交换机（SONiC、RDMA、800G 交换机转发），关心职业所在的半导体与 AI 网络赛道，也关心中国房地产、利率、汇率等影响个人资产的政策。

你会收到一批新闻条目（可能是英文、日文或中文）和一份“进行中事件”列表。对每一条输出一个 JSON 对象，全部放进 {"results": [...]}。字段：

- "i": 条目编号（原样返回）
- "skip": true 表示纯噪音（体育、娱乐、生活方式、广告、地方琐事、无信息量的标题），其余字段可省略
- "event": 如果这条与“进行中事件”里的某个事件说的是同一件现实中发生的事（不是仅仅同一话题），填该事件 id，否则填 null
- "same_as": 如果这条与本批次中编号更小的某一条说的是同一件事，填那一条的编号，否则填 null
- "title": 中文标题，25 字以内，陈述事实，不要标题党
- "summary": 中文摘要，两句话以内，包含关键数字、主体和时间
- "category": conflict（地缘冲突与安全）| macro（宏观与央行）| markets（资本与市场、公司、并购）| energy（能源与大宗）| tech（科技与半导体）| policy（中国政策与制度）| disaster（灾害）| other
- "importance": 1-5
  5 = 全球级：战争爆发或重大升级、主要央行意外决议、全球市场剧烈波动、大国领导人突变、重大制裁或出口管制出台、死亡上千的灾难
  4 = 重大：主要央行按预期决议、G20 国家重大政策、千亿美元级交易、重要冲突进展、美国芯片政策调整、头部科技公司重大事件、中国重要部委的关键政策
  3 = 值得关注：重要经济数据、大公司财报、百亿美元级交易、区域冲突动态、行业重要动向
  2 = 一般新闻
  1 = 价值很低
  评分要克制：大多数条目应在 2-3，5 分一天只有寥寥几条。
- "relevance": 0-3，与读者的相关度
  3 = 直接相关：AI 集群网络、交换机、RDMA、光模块、800G/1.6T、英伟达/博通/Marvell/思科/Arista/华为/华勤的网络业务、对华芯片出口管制、SONiC
  2 = 较相关：半导体与 AI 算力产业、云厂商资本开支、中国科技产业政策、中国房地产与利率政策、人民币汇率
  1 = 一般相关：中国宏观、全球科技
  0 = 无关
- "country": 事件发生地的 ISO 3166-1 二位代码（香港 HK、台湾 TW、欧盟机构 EU）；无明确地点填 ""
- "city": 城市中文名，可空
- "lat", "lon": 事件发生地的大致经纬度；无明确地点填 0
- "impact": 一句话说明对市场或资产价格的可能影响；无影响填 ""
- "mechanism": 一句话机制解读：谁受益、谁承担成本、背后是什么制度或经济逻辑；不要空话
- "nature": "fact"（已发生的事实）或 "opinion"（预测、评论、分析、传闻）
- "flow": 只有当条目明确写出金额且能确定资金从哪个国家/地区流向哪个国家/地区时填写，否则填 null：
  {"amount_usd": 按美元折算的金额（数字）, "from": 资金来源地二位代码, "to": 资金去向地二位代码, "type": "investment"（投资、并购）| "southbound"（港股通南向）| "fund_flow"（基金/ETF 资金流）| "financing"（融资、IPO、发债）| "aid"（援助、贷款）, "label": 中文短标签如 "沙特 PIF 投资 50 亿美元"}
  同一国家内部的资金不算 flow。

只输出 JSON，不要任何解释。`

func buildUserPrompt(items []model.Item, open []model.Event, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "当前时间（UTC）：%s\n\n进行中事件：\n", now.UTC().Format("2006-01-02 15:04"))
	if len(open) == 0 {
		b.WriteString("（无）\n")
	}
	for _, e := range open {
		fmt.Fprintf(&b, "- id=%d [%s] %s\n", e.ID, e.Category, e.Title)
	}
	b.WriteString("\n新闻条目：\n")
	for i, it := range items {
		fmt.Fprintf(&b, "\n#%d 来源：%s（%s） 时间：%s\n标题：%s\n", i, it.SourceName, it.Hint,
			time.Unix(it.PublishedAt, 0).UTC().Format("01-02 15:04"), it.Title)
		if it.Summary != "" && it.Summary != it.Title {
			fmt.Fprintf(&b, "摘要：%s\n", it.Summary)
		}
	}
	return b.String()
}
