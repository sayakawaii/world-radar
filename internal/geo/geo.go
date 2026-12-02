// Package geo validates classifier coordinates against a built-in table of
// country centroids, and resolves country codes for flow arcs.
package geo

import (
	"math"
	"strconv"
	"strings"
)

type Country struct {
	Code   string
	Name   string
	Lat    float64
	Lon    float64
	Radius float64 // km; roughly how far a point inside can be from the centroid
}

var countries = map[string]Country{}

func init() {
	for _, line := range strings.Split(strings.TrimSpace(table), "\n") {
		f := strings.Split(strings.TrimSpace(line), ",")
		if len(f) != 5 {
			continue
		}
		lat, _ := strconv.ParseFloat(f[2], 64)
		lon, _ := strconv.ParseFloat(f[3], 64)
		r, _ := strconv.ParseFloat(f[4], 64)
		countries[f[0]] = Country{Code: f[0], Name: f[1], Lat: lat, Lon: lon, Radius: r}
	}
}

// Lookup returns the country for an ISO 3166-1 alpha-2 code.
func Lookup(code string) (Country, bool) {
	c, ok := countries[strings.ToUpper(strings.TrimSpace(code))]
	return c, ok
}

// Resolve decides where to put an event. A plausible classifier point inside
// the named country wins; otherwise the country centroid; otherwise a
// plausible point with an unknown country. ok is false when nothing usable
// was given.
func Resolve(code string, lat, lon float64) (float64, float64, bool) {
	valid := lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && !(lat == 0 && lon == 0)
	c, known := Lookup(code)
	switch {
	case known && valid && Distance(lat, lon, c.Lat, c.Lon) <= c.Radius*1.3:
		return lat, lon, true
	case known:
		return c.Lat, c.Lon, true
	case valid && code == "":
		return lat, lon, true
	}
	return 0, 0, false
}

// Distance is the great-circle distance in km.
func Distance(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dp := (lat2 - lat1) * math.Pi / 180
	dl := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(a)))
}

// Regional pseudo-codes the classifier may use for flows: EU, GLOBAL.
// code,name,lat,lon,radius_km
const table = `
US,美国,39.8,-98.6,2800
CA,加拿大,56.1,-106.3,2800
MX,墨西哥,23.6,-102.6,1400
BR,巴西,-14.2,-51.9,2400
AR,阿根廷,-38.4,-63.6,1800
CL,智利,-35.7,-71.5,2200
CO,哥伦比亚,4.6,-74.3,900
PE,秘鲁,-9.2,-75.0,1000
VE,委内瑞拉,6.4,-66.6,800
EC,厄瓜多尔,-1.8,-78.2,600
BO,玻利维亚,-16.3,-63.6,800
PY,巴拉圭,-23.4,-58.4,600
UY,乌拉圭,-32.5,-55.8,400
CU,古巴,21.5,-77.8,600
HT,海地,19.0,-72.3,200
DO,多米尼加,18.7,-70.2,250
PA,巴拿马,8.5,-80.8,350
GT,危地马拉,15.8,-90.2,300
HN,洪都拉斯,15.2,-86.2,350
NI,尼加拉瓜,12.9,-85.2,300
SV,萨尔瓦多,13.8,-88.9,150
CR,哥斯达黎加,9.7,-83.8,250
JM,牙买加,18.1,-77.3,150
PR,波多黎各,18.2,-66.6,150
GB,英国,54.0,-2.5,700
IE,爱尔兰,53.4,-8.2,300
FR,法国,46.6,2.2,700
DE,德国,51.2,10.4,500
NL,荷兰,52.1,5.3,200
BE,比利时,50.5,4.5,180
LU,卢森堡,49.8,6.1,60
CH,瑞士,46.8,8.2,250
AT,奥地利,47.5,14.6,350
IT,意大利,42.8,12.6,700
ES,西班牙,40.2,-3.6,700
PT,葡萄牙,39.6,-8.0,400
GR,希腊,39.1,22.0,450
DK,丹麦,56.0,10.0,300
NO,挪威,64.5,13.0,1100
SE,瑞典,62.0,15.0,900
FI,芬兰,64.0,26.0,700
IS,冰岛,64.9,-18.6,300
PL,波兰,52.1,19.4,450
CZ,捷克,49.8,15.5,300
SK,斯洛伐克,48.7,19.7,250
HU,匈牙利,47.2,19.5,300
RO,罗马尼亚,45.9,25.0,400
BG,保加利亚,42.7,25.5,300
RS,塞尔维亚,44.0,20.9,300
HR,克罗地亚,45.1,15.2,350
SI,斯洛文尼亚,46.1,14.9,150
BA,波黑,44.2,17.7,200
AL,阿尔巴尼亚,41.2,20.2,200
MK,北马其顿,41.6,21.7,150
ME,黑山,42.7,19.4,120
XK,科索沃,42.6,20.9,100
MD,摩尔多瓦,47.4,28.4,250
UA,乌克兰,48.4,31.2,800
BY,白俄罗斯,53.7,28.0,400
LT,立陶宛,55.2,23.9,250
LV,拉脱维亚,56.9,24.6,250
EE,爱沙尼亚,58.6,25.0,200
RU,俄罗斯,61.5,90.0,5500
TR,土耳其,39.0,35.2,900
CY,塞浦路斯,35.1,33.4,120
GE,格鲁吉亚,42.3,43.4,300
AM,亚美尼亚,40.1,45.0,200
AZ,阿塞拜疆,40.1,47.6,300
KZ,哈萨克斯坦,48.0,67.0,1600
UZ,乌兹别克斯坦,41.4,64.6,800
TM,土库曼斯坦,39.0,59.6,600
KG,吉尔吉斯斯坦,41.2,74.8,400
TJ,塔吉克斯坦,38.9,71.3,350
AF,阿富汗,33.9,67.7,700
PK,巴基斯坦,30.4,69.3,1000
IN,印度,21.0,78.9,1800
BD,孟加拉国,23.7,90.4,350
NP,尼泊尔,28.4,84.1,450
LK,斯里兰卡,7.9,80.8,250
MM,缅甸,19.8,96.0,900
TH,泰国,15.9,100.9,800
LA,老挝,19.9,102.5,600
KH,柬埔寨,12.6,104.9,400
VN,越南,16.0,106.0,900
MY,马来西亚,4.2,108.0,1100
SG,新加坡,1.35,103.8,40
ID,印度尼西亚,-2.5,118.0,2600
PH,菲律宾,12.9,121.8,1000
CN,中国,35.0,104.2,2600
HK,香港,22.32,114.17,40
MO,澳门,22.2,113.55,20
TW,台湾,23.7,121.0,250
JP,日本,36.2,138.3,1300
KR,韩国,36.5,127.9,350
KP,朝鲜,40.3,127.5,400
MN,蒙古,46.9,103.8,1200
IR,伊朗,32.4,53.7,1100
IQ,伊拉克,33.2,43.7,600
SY,叙利亚,34.8,38.9,400
LB,黎巴嫩,33.9,35.9,120
IL,以色列,31.4,35.0,250
PS,巴勒斯坦,31.9,35.2,120
JO,约旦,31.2,36.5,300
SA,沙特阿拉伯,23.9,45.1,1300
AE,阿联酋,24.2,54.4,350
QA,卡塔尔,25.3,51.2,120
KW,科威特,29.3,47.5,150
BH,巴林,26.0,50.55,50
OM,阿曼,21.5,55.9,700
YE,也门,15.6,48.5,700
EG,埃及,26.8,30.8,900
LY,利比亚,26.3,17.2,1100
TN,突尼斯,34.0,9.5,450
DZ,阿尔及利亚,28.0,1.7,1400
MA,摩洛哥,31.8,-7.1,800
SD,苏丹,15.5,30.2,1200
SS,南苏丹,7.0,30.0,700
ET,埃塞俄比亚,9.1,40.5,900
ER,厄立特里亚,15.2,39.8,400
DJ,吉布提,11.8,42.6,120
SO,索马里,5.2,46.2,900
KE,肯尼亚,0.0,37.9,700
UG,乌干达,1.4,32.3,400
RW,卢旺达,-1.9,29.9,150
TZ,坦桑尼亚,-6.4,34.9,800
CD,刚果（金）,-2.9,23.7,1300
CG,刚果（布）,-0.7,15.2,600
CF,中非,6.6,20.9,700
CM,喀麦隆,7.4,12.4,700
NG,尼日利亚,9.1,8.7,800
NE,尼日尔,17.6,8.1,1000
ML,马里,17.6,-4.0,1100
BF,布基纳法索,12.2,-1.6,500
TD,乍得,15.5,18.7,1000
SN,塞内加尔,14.5,-14.5,400
GH,加纳,7.9,-1.0,450
CI,科特迪瓦,7.5,-5.5,450
LR,利比里亚,6.4,-9.4,300
SL,塞拉利昂,8.5,-11.8,250
GN,几内亚,9.9,-9.7,450
MR,毛里塔尼亚,21.0,-10.9,900
AO,安哥拉,-11.2,17.9,900
ZM,赞比亚,-13.1,27.8,700
ZW,津巴布韦,-19.0,29.2,500
MZ,莫桑比克,-18.7,35.5,1000
MW,马拉维,-13.3,34.3,450
MG,马达加斯加,-18.8,46.9,800
NA,纳米比亚,-22.9,18.5,800
BW,博茨瓦纳,-22.3,24.7,600
ZA,南非,-30.6,22.9,900
AU,澳大利亚,-25.3,133.8,2600
NZ,新西兰,-41.0,174.0,900
PG,巴布亚新几内亚,-6.3,143.9,700
FJ,斐济,-17.7,178.1,300
EU,欧盟,50.8,4.4,1500
`
