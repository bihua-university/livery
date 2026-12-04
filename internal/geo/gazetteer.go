package geo

// The gazetteer: the countries and cities proxy nodes are usually named after, and the airports
// Cloudflare names its data centres by. Coordinates are decimal degrees of the city centre.

// countryRow is a country or territory. A node named only after it is drawn at its hub city.
type countryRow struct {
	code   string // ISO 3166-1 alpha-2
	zh, en string // display names, which also name it in a node's name
	hub    string // English name of a row of cityRows
	codes  string // space-separated code words that name it when written as a word of their own
	names  string // further names, separated by |
}

// cityRow is a city. One that bears its country's name, as Singapore does, adds no names of its
// own: the country's row has them.
type cityRow struct {
	country  string // ISO 3166-1 alpha-2
	zh, en   string
	lat, lon float64
	airports string // space-separated IATA codes, as a Cloudflare trace's colo
	codes    string // space-separated code words that name it in a node's name
	names    string // further names, separated by |
}

var countryRows = []countryRow{
	// East Asia
	{"HK", "香港", "Hong Kong", "Hong Kong", "HK HKG", "中国香港|中國香港|Hongkong"},
	{"MO", "澳门", "Macau", "Macau", "MO MAC", "澳門|中国澳门|中國澳門|Macao"},
	{"TW", "台湾", "Taiwan", "Taipei", "TW TWN", "台灣|臺灣|中国台湾|中國台灣"},
	{"JP", "日本", "Japan", "Tokyo", "JP JPN", ""},
	{"KR", "韩国", "South Korea", "Seoul", "KR KOR", "韓國|南韩|南韓|Korea"},
	{"CN", "中国", "China", "Beijing", "CN CHN", "中國|大陆|大陸|回国|回國"},
	{"MN", "蒙古", "Mongolia", "Ulaanbaatar", "MNG", "蒙古国|蒙古國"},

	// Southeast Asia
	{"SG", "新加坡", "Singapore", "Singapore", "SG SGP SIN", "狮城|獅城|星加坡"},
	{"MY", "马来西亚", "Malaysia", "Kuala Lumpur", "MY MYS", "馬來西亞|大马|大馬"},
	{"TH", "泰国", "Thailand", "Bangkok", "TH THA", "泰國"},
	{"VN", "越南", "Vietnam", "Ho Chi Minh City", "VN VNM", "Viet Nam"},
	{"PH", "菲律宾", "Philippines", "Manila", "PH PHL", "菲律賓"},
	{"ID", "印度尼西亚", "Indonesia", "Jakarta", "IDN", "印度尼西亞|印尼"},
	{"KH", "柬埔寨", "Cambodia", "Phnom Penh", "KH KHM", ""},
	{"MM", "缅甸", "Myanmar", "Yangon", "MMR", "緬甸|Burma"},
	{"LA", "老挝", "Laos", "Vientiane", "LAO", "老撾|寮国|寮國"},

	// South Asia
	{"IN", "印度", "India", "Mumbai", "IN IND", ""},
	{"PK", "巴基斯坦", "Pakistan", "Karachi", "PAK", ""},
	{"BD", "孟加拉国", "Bangladesh", "Dhaka", "BGD", "孟加拉國|孟加拉"},
	{"NP", "尼泊尔", "Nepal", "Kathmandu", "NPL", "尼泊爾"},
	{"LK", "斯里兰卡", "Sri Lanka", "Colombo", "LK LKA", "斯里蘭卡"},

	// Central and West Asia
	{"KZ", "哈萨克斯坦", "Kazakhstan", "Almaty", "KZ KAZ", "哈薩克斯坦|哈萨克|哈薩克"},
	{"UZ", "乌兹别克斯坦", "Uzbekistan", "Tashkent", "UZ UZB", "烏茲別克斯坦|乌兹别克|烏茲別克"},
	{"AE", "阿联酋", "United Arab Emirates", "Dubai", "AE ARE UAE", "阿聯酋|Emirates"},
	{"SA", "沙特阿拉伯", "Saudi Arabia", "Riyadh", "SAU", "沙特|沙烏地阿拉伯|沙烏地"},
	{"IL", "以色列", "Israel", "Tel Aviv", "IL ISR", ""},
	{"TR", "土耳其", "Turkey", "Istanbul", "TR TUR", "Turkiye"},
	{"QA", "卡塔尔", "Qatar", "Doha", "QAT", "卡塔爾|卡達"},
	{"BH", "巴林", "Bahrain", "Manama", "BHR", ""},
	{"IR", "伊朗", "Iran", "Tehran", "IRN", ""},

	// Oceania
	{"AU", "澳大利亚", "Australia", "Sydney", "AU AUS", "澳大利亞|澳洲"},
	{"NZ", "新西兰", "New Zealand", "Auckland", "NZ NZL", "新西蘭|紐西蘭"},

	// Europe
	{"GB", "英国", "United Kingdom", "London", "GB GBR UK", "英國|英格兰|英格蘭|Britain|Great Britain|England"},
	{"IE", "爱尔兰", "Ireland", "Dublin", "IRL", "愛爾蘭"},
	{"FR", "法国", "France", "Paris", "FR", "法國"},
	{"DE", "德国", "Germany", "Frankfurt", "DE DEU GER", "德國|Deutschland"},
	{"NL", "荷兰", "Netherlands", "Amsterdam", "NL NLD", "荷蘭|Holland|Nederland"},
	{"BE", "比利时", "Belgium", "Brussels", "BE BEL", "比利時"},
	{"LU", "卢森堡", "Luxembourg", "Luxembourg", "LU LUX", "盧森堡"},
	{"CH", "瑞士", "Switzerland", "Zurich", "CH CHE", ""},
	{"AT", "奥地利", "Austria", "Vienna", "AUT", "奧地利"},
	{"IT", "意大利", "Italy", "Milan", "IT ITA", "義大利"},
	{"ES", "西班牙", "Spain", "Madrid", "ES ESP", ""},
	{"PT", "葡萄牙", "Portugal", "Lisbon", "PRT", ""},
	{"SE", "瑞典", "Sweden", "Stockholm", "SE SWE", ""},
	{"NO", "挪威", "Norway", "Oslo", "NOR", ""},
	{"DK", "丹麦", "Denmark", "Copenhagen", "DK DNK", "丹麥"},
	{"FI", "芬兰", "Finland", "Helsinki", "FI FIN", "芬蘭"},
	{"IS", "冰岛", "Iceland", "Reykjavik", "ISL", "冰島"},
	{"PL", "波兰", "Poland", "Warsaw", "PL POL", "波蘭"},
	{"CZ", "捷克", "Czechia", "Prague", "CZ CZE", "Czech Republic|Czech"},
	{"HU", "匈牙利", "Hungary", "Budapest", "HU HUN", ""},
	{"RO", "罗马尼亚", "Romania", "Bucharest", "RO ROU", "羅馬尼亞"},
	{"BG", "保加利亚", "Bulgaria", "Sofia", "BG BGR", "保加利亞"},
	{"GR", "希腊", "Greece", "Athens", "GR GRC", "希臘"},
	{"UA", "乌克兰", "Ukraine", "Kyiv", "UKR", "烏克蘭"},
	{"RU", "俄罗斯", "Russia", "Moscow", "RU RUS", "俄羅斯|俄国|俄國"},
	{"EE", "爱沙尼亚", "Estonia", "Tallinn", "EE EST", "愛沙尼亞"},
	{"LV", "拉脱维亚", "Latvia", "Riga", "LV LVA", "拉脫維亞"},
	{"LT", "立陶宛", "Lithuania", "Vilnius", "LT LTU", ""},
	{"RS", "塞尔维亚", "Serbia", "Belgrade", "SRB", "塞爾維亞"},
	{"HR", "克罗地亚", "Croatia", "Zagreb", "HRV", "克羅地亞|克羅埃西亞"},
	{"MD", "摩尔多瓦", "Moldova", "Chisinau", "MDA", "摩爾多瓦"},
	{"SK", "斯洛伐克", "Slovakia", "Bratislava", "SVK", ""},
	{"SI", "斯洛文尼亚", "Slovenia", "Ljubljana", "SVN", "斯洛文尼亞"},
	{"CY", "塞浦路斯", "Cyprus", "Nicosia", "CYP", "賽普勒斯"},

	// The Americas
	{"US", "美国", "United States", "Los Angeles", "US USA", "美國|America|United States of America"},
	{"CA", "加拿大", "Canada", "Toronto", "CA CAN", ""},
	{"MX", "墨西哥", "Mexico", "Mexico City", "MX MEX", ""},
	{"BR", "巴西", "Brazil", "São Paulo", "BR BRA", "Brasil"},
	{"AR", "阿根廷", "Argentina", "Buenos Aires", "AR ARG", ""},
	{"CL", "智利", "Chile", "Santiago", "CHL", ""},
	{"CO", "哥伦比亚", "Colombia", "Bogotá", "", "哥倫比亞"},
	{"PE", "秘鲁", "Peru", "Lima", "", "秘魯"},

	// Africa
	{"ZA", "南非", "South Africa", "Johannesburg", "ZA ZAF", ""},
	{"EG", "埃及", "Egypt", "Cairo", "EG EGY", ""},
	{"NG", "尼日利亚", "Nigeria", "Lagos", "NG NGA", "尼日利亞|奈及利亞"},
	{"KE", "肯尼亚", "Kenya", "Nairobi", "KE KEN", "肯尼亞|肯亞"},
	{"MA", "摩洛哥", "Morocco", "Casablanca", "", ""},
}

var cityRows = []cityRow{
	// East Asia
	{"HK", "香港", "Hong Kong", 22.32, 114.17, "HKG", "", ""},
	{"MO", "澳门", "Macau", 22.20, 113.55, "MFM", "", ""},
	{"TW", "台北", "Taipei", 25.03, 121.57, "TPE", "TPE", "臺北|新北"},
	{"TW", "高雄", "Kaohsiung", 22.63, 120.30, "KHH", "", ""},
	{"TW", "新竹", "Hsinchu", 24.80, 120.97, "", "", ""},
	{"TW", "彰化", "Changhua", 24.08, 120.54, "", "", ""},
	{"JP", "东京", "Tokyo", 35.68, 139.69, "NRT HND", "NRT HND TYO", "東京"},
	{"JP", "大阪", "Osaka", 34.69, 135.50, "KIX ITM", "KIX OSA", ""},
	{"JP", "名古屋", "Nagoya", 35.18, 136.91, "NGO", "", ""},
	{"JP", "福冈", "Fukuoka", 33.59, 130.40, "FUK", "", "福岡"},
	{"JP", "札幌", "Sapporo", 43.06, 141.35, "CTS", "", ""},
	{"JP", "埼玉", "Saitama", 35.86, 139.65, "", "", ""},
	{"JP", "冲绳", "Okinawa", 26.21, 127.68, "OKA", "", "沖繩|那霸|Naha"},
	{"KR", "首尔", "Seoul", 37.57, 126.98, "ICN GMP", "ICN SEL", "首爾|汉城|漢城"},
	{"KR", "釜山", "Busan", 35.18, 129.08, "PUS", "", ""},
	{"KR", "春川", "Chuncheon", 37.88, 127.73, "", "", ""},
	{"KR", "仁川", "Incheon", 37.46, 126.71, "", "", ""},
	{"MN", "乌兰巴托", "Ulaanbaatar", 47.89, 106.91, "UBN ULN", "", "烏蘭巴托|Ulan Bator"},
	{"CN", "北京", "Beijing", 39.90, 116.40, "PEK PKX", "", ""},
	{"CN", "上海", "Shanghai", 31.23, 121.47, "PVG SHA", "", ""},
	{"CN", "广州", "Guangzhou", 23.13, 113.26, "CAN", "", "廣州"},
	{"CN", "深圳", "Shenzhen", 22.54, 114.06, "SZX", "", ""},
	{"CN", "杭州", "Hangzhou", 30.27, 120.16, "HGH", "", ""},
	{"CN", "南京", "Nanjing", 32.06, 118.80, "NKG", "", ""},
	{"CN", "苏州", "Suzhou", 31.30, 120.59, "", "", "蘇州"},
	{"CN", "宁波", "Ningbo", 29.87, 121.54, "NGB", "", "寧波"},
	{"CN", "厦门", "Xiamen", 24.48, 118.09, "XMN", "", "廈門"},
	{"CN", "福州", "Fuzhou", 26.07, 119.30, "FOC", "", ""},
	{"CN", "东莞", "Dongguan", 23.02, 113.75, "", "", "東莞"},
	{"CN", "佛山", "Foshan", 23.02, 113.12, "FUO", "", ""},
	{"CN", "武汉", "Wuhan", 30.59, 114.31, "WUH", "", "武漢"},
	{"CN", "长沙", "Changsha", 28.23, 112.94, "CSX", "", "長沙"},
	{"CN", "郑州", "Zhengzhou", 34.75, 113.63, "CGO", "", "鄭州"},
	{"CN", "成都", "Chengdu", 30.57, 104.07, "CTU TFU", "", ""},
	{"CN", "重庆", "Chongqing", 29.56, 106.55, "CKG", "", "重慶"},
	{"CN", "西安", "Xi'an", 34.34, 108.94, "XIY", "", "Xian"},
	{"CN", "昆明", "Kunming", 25.04, 102.71, "KMG", "", ""},
	{"CN", "天津", "Tianjin", 39.13, 117.20, "TSN", "", ""},
	{"CN", "济南", "Jinan", 36.65, 117.12, "TNA", "", "濟南"},
	{"CN", "青岛", "Qingdao", 36.07, 120.38, "TAO", "", "青島"},
	{"CN", "沈阳", "Shenyang", 41.80, 123.43, "SHE", "", "瀋陽"},
	{"CN", "呼和浩特", "Hohhot", 40.84, 111.75, "HET", "", "内蒙古|內蒙古"},
	{"CN", "乌鲁木齐", "Urumqi", 43.83, 87.62, "URC", "", "烏魯木齊|新疆"},

	// Southeast Asia
	{"SG", "新加坡", "Singapore", 1.35, 103.82, "SIN", "", ""},
	{"MY", "吉隆坡", "Kuala Lumpur", 3.14, 101.69, "KUL", "KUL", ""},
	{"MY", "新山", "Johor Bahru", 1.49, 103.74, "JHB", "", "柔佛|Johor"},
	{"TH", "曼谷", "Bangkok", 13.76, 100.50, "BKK", "BKK", ""},
	{"VN", "胡志明市", "Ho Chi Minh City", 10.82, 106.63, "SGN", "", "胡志明|西贡|西貢|Ho Chi Minh|Saigon"},
	{"VN", "河内", "Hanoi", 21.03, 105.85, "HAN", "", "河內"},
	{"PH", "马尼拉", "Manila", 14.60, 120.98, "MNL", "MNL", "馬尼拉"},
	{"ID", "雅加达", "Jakarta", -6.21, 106.85, "CGK", "", "雅加達"},
	{"KH", "金边", "Phnom Penh", 11.56, 104.92, "PNH", "", "金邊"},
	{"MM", "仰光", "Yangon", 16.87, 96.20, "RGN", "", ""},
	{"LA", "万象", "Vientiane", 17.97, 102.63, "VTE", "", "永珍"},

	// South Asia
	{"IN", "孟买", "Mumbai", 19.08, 72.88, "BOM", "BOM", "孟買"},
	{"IN", "新德里", "New Delhi", 28.61, 77.21, "DEL", "", "德里|Delhi"},
	{"IN", "班加罗尔", "Bangalore", 12.97, 77.59, "BLR", "", "班加羅爾|Bengaluru"},
	{"IN", "金奈", "Chennai", 13.08, 80.27, "MAA", "", "清奈"},
	{"IN", "海得拉巴", "Hyderabad", 17.39, 78.49, "HYD", "", "海德拉巴"},
	{"PK", "卡拉奇", "Karachi", 24.86, 67.01, "KHI", "", ""},
	{"BD", "达卡", "Dhaka", 23.81, 90.41, "DAC", "", "達卡"},
	{"NP", "加德满都", "Kathmandu", 27.72, 85.32, "KTM", "", "加德滿都"},
	{"LK", "科伦坡", "Colombo", 6.93, 79.86, "CMB", "", "科倫坡"},

	// Central and West Asia
	{"KZ", "阿拉木图", "Almaty", 43.24, 76.89, "ALA", "", "阿拉木圖"},
	{"UZ", "塔什干", "Tashkent", 41.30, 69.24, "TAS", "", ""},
	{"AE", "迪拜", "Dubai", 25.20, 55.27, "DXB", "DXB", "杜拜"},
	{"AE", "阿布扎比", "Abu Dhabi", 24.45, 54.38, "AUH", "", "阿布達比"},
	{"SA", "利雅得", "Riyadh", 24.71, 46.68, "RUH", "", ""},
	{"SA", "吉达", "Jeddah", 21.49, 39.19, "JED", "", "吉達"},
	{"IL", "特拉维夫", "Tel Aviv", 32.09, 34.78, "TLV", "", "特拉維夫"},
	{"TR", "伊斯坦布尔", "Istanbul", 41.01, 28.98, "IST", "", "伊斯坦布爾|伊斯坦堡"},
	{"QA", "多哈", "Doha", 25.29, 51.53, "DOH", "", ""},
	{"BH", "麦纳麦", "Manama", 26.23, 50.59, "BAH", "", "麥納麥"},
	{"IR", "德黑兰", "Tehran", 35.69, 51.39, "IKA", "", "德黑蘭"},

	// Oceania
	{"AU", "悉尼", "Sydney", -33.87, 151.21, "SYD", "SYD", "雪梨"},
	{"AU", "墨尔本", "Melbourne", -37.81, 144.96, "MEL", "", "墨爾本"},
	{"AU", "布里斯班", "Brisbane", -27.47, 153.03, "BNE", "", ""},
	{"AU", "珀斯", "Perth", -31.95, 115.86, "PER", "", "伯斯"},
	{"AU", "阿德莱德", "Adelaide", -34.93, 138.60, "ADL", "", "阿德萊德"},
	{"NZ", "奥克兰", "Auckland", -36.85, 174.76, "AKL", "", "奧克蘭"},

	// Europe
	{"GB", "伦敦", "London", 51.51, -0.13, "LHR LGW", "LHR LON", "倫敦"},
	{"GB", "曼彻斯特", "Manchester", 53.48, -2.24, "MAN", "", "曼徹斯特"},
	{"IE", "都柏林", "Dublin", 53.35, -6.26, "DUB", "", ""},
	{"FR", "巴黎", "Paris", 48.86, 2.35, "CDG ORY", "CDG", ""},
	{"FR", "马赛", "Marseille", 43.30, 5.37, "MRS", "", "馬賽"},
	{"DE", "法兰克福", "Frankfurt", 50.11, 8.68, "FRA", "FRA", "法蘭克福"},
	{"DE", "柏林", "Berlin", 52.52, 13.40, "BER TXL", "", ""},
	{"DE", "慕尼黑", "Munich", 48.14, 11.58, "MUC", "", "München"},
	{"DE", "杜塞尔多夫", "Düsseldorf", 51.23, 6.78, "DUS", "", "杜塞爾多夫"},
	{"DE", "汉堡", "Hamburg", 53.55, 9.99, "HAM", "", "漢堡"},
	{"DE", "纽伦堡", "Nuremberg", 49.45, 11.08, "NUE", "", "紐倫堡|Nürnberg"},
	{"NL", "阿姆斯特丹", "Amsterdam", 52.37, 4.90, "AMS", "AMS", ""},
	{"BE", "布鲁塞尔", "Brussels", 50.85, 4.35, "BRU", "", "布魯塞爾"},
	{"LU", "卢森堡", "Luxembourg", 49.61, 6.13, "LUX", "", ""},
	{"CH", "苏黎世", "Zurich", 47.37, 8.54, "ZRH", "ZRH", "蘇黎世|Zürich"},
	{"CH", "日内瓦", "Geneva", 46.20, 6.14, "GVA", "", "日內瓦"},
	{"AT", "维也纳", "Vienna", 48.21, 16.37, "VIE", "", "維也納|Wien"},
	{"IT", "米兰", "Milan", 45.46, 9.19, "MXP LIN", "", "米蘭|Milano"},
	{"IT", "罗马", "Rome", 41.90, 12.50, "FCO", "", "羅馬|Roma"},
	{"ES", "马德里", "Madrid", 40.42, -3.70, "MAD", "", "馬德里"},
	{"ES", "巴塞罗那", "Barcelona", 41.39, 2.17, "BCN", "", "巴塞羅那|巴塞隆納"},
	{"PT", "里斯本", "Lisbon", 38.72, -9.14, "LIS", "", "Lisboa"},
	{"SE", "斯德哥尔摩", "Stockholm", 59.33, 18.07, "ARN", "", "斯德哥爾摩"},
	{"NO", "奥斯陆", "Oslo", 59.91, 10.75, "OSL", "", "奧斯陸"},
	{"DK", "哥本哈根", "Copenhagen", 55.68, 12.57, "CPH", "", ""},
	{"FI", "赫尔辛基", "Helsinki", 60.17, 24.94, "HEL", "", "赫爾辛基"},
	{"IS", "雷克雅未克", "Reykjavik", 64.15, -21.94, "KEF", "", "雷克雅維克"},
	{"PL", "华沙", "Warsaw", 52.23, 21.01, "WAW", "", "華沙"},
	{"CZ", "布拉格", "Prague", 50.08, 14.44, "PRG", "", ""},
	{"HU", "布达佩斯", "Budapest", 47.50, 19.04, "BUD", "", "布達佩斯"},
	{"RO", "布加勒斯特", "Bucharest", 44.43, 26.10, "OTP", "", ""},
	{"BG", "索非亚", "Sofia", 42.70, 23.32, "SOF", "", "索非亞|索菲亞"},
	{"GR", "雅典", "Athens", 37.98, 23.73, "ATH", "", ""},
	{"UA", "基辅", "Kyiv", 50.45, 30.52, "KBP", "", "基輔|Kiev"},
	{"RU", "莫斯科", "Moscow", 55.76, 37.62, "SVO DME", "", ""},
	{"RU", "圣彼得堡", "Saint Petersburg", 59.93, 30.34, "LED", "", "聖彼得堡|St Petersburg"},
	{"RU", "新西伯利亚", "Novosibirsk", 55.03, 82.92, "OVB", "", "新西伯利亞"},
	{"RU", "海参崴", "Vladivostok", 43.12, 131.89, "VVO", "", "海參崴|符拉迪沃斯托克"},
	{"RU", "伯力", "Khabarovsk", 48.48, 135.08, "KHV", "", "哈巴罗夫斯克"},
	{"EE", "塔林", "Tallinn", 59.44, 24.75, "TLL", "", ""},
	{"LV", "里加", "Riga", 56.95, 24.11, "RIX", "", ""},
	{"LT", "维尔纽斯", "Vilnius", 54.69, 25.28, "VNO", "", "維爾紐斯"},
	{"RS", "贝尔格莱德", "Belgrade", 44.79, 20.45, "BEG", "", "貝爾格萊德"},
	{"HR", "萨格勒布", "Zagreb", 45.81, 15.98, "ZAG", "", "薩格勒布"},
	{"MD", "基希讷乌", "Chisinau", 47.01, 28.86, "KIV RMO", "", ""},
	{"SK", "布拉迪斯拉发", "Bratislava", 48.15, 17.11, "BTS", "", ""},
	{"SI", "卢布尔雅那", "Ljubljana", 46.06, 14.51, "LJU", "", ""},
	{"CY", "尼科西亚", "Nicosia", 35.17, 33.36, "LCA", "", ""},

	// The Americas
	{"US", "洛杉矶", "Los Angeles", 34.05, -118.24, "LAX", "LAX LA", "洛杉磯|美西"},
	{"US", "圣何塞", "San Jose", 37.34, -121.89, "SJC", "SJC SJ", "聖何塞|圣荷西|聖荷西|硅谷|矽谷|Silicon Valley"},
	{"US", "旧金山", "San Francisco", 37.77, -122.42, "SFO", "SFO SF", "舊金山|三藩市"},
	{"US", "弗里蒙特", "Fremont", 37.55, -121.99, "", "", "费利蒙|費利蒙"},
	{"US", "圣克拉拉", "Santa Clara", 37.35, -121.96, "", "", "聖克拉拉"},
	{"US", "圣迭戈", "San Diego", 32.72, -117.16, "SAN", "", "聖地牙哥"},
	{"US", "西雅图", "Seattle", 47.61, -122.33, "SEA", "SEA", "西雅圖"},
	{"US", "波特兰", "Portland", 45.52, -122.68, "PDX", "PDX", "波特蘭|俄勒冈|俄勒岡|Oregon"},
	{"US", "拉斯维加斯", "Las Vegas", 36.17, -115.14, "LAS", "", "拉斯維加斯"},
	{"US", "凤凰城", "Phoenix", 33.45, -112.07, "PHX", "PHX", "鳳凰城|菲尼克斯"},
	{"US", "盐湖城", "Salt Lake City", 40.76, -111.89, "SLC", "SLC", "鹽湖城|犹他|猶他|Utah"},
	{"US", "丹佛", "Denver", 39.74, -104.99, "DEN", "", ""},
	{"US", "达拉斯", "Dallas", 32.78, -96.80, "DFW", "DFW", "達拉斯|德克萨斯|德克薩斯|德州|得州|Texas"},
	{"US", "休斯顿", "Houston", 29.76, -95.37, "IAH", "", "休斯敦|休士頓"},
	{"US", "堪萨斯城", "Kansas City", 39.10, -94.58, "MCI", "", "堪萨斯|堪薩斯"},
	{"US", "芝加哥", "Chicago", 41.88, -87.63, "ORD", "ORD", ""},
	{"US", "哥伦布", "Columbus", 39.96, -83.00, "CMH", "", "哥倫布|俄亥俄|Ohio"},
	{"US", "亚特兰大", "Atlanta", 33.75, -84.39, "ATL", "ATL", "亞特蘭大"},
	{"US", "迈阿密", "Miami", 25.76, -80.19, "MIA", "MIA", "邁阿密"},
	{"US", "阿什本", "Ashburn", 39.04, -77.49, "IAD", "IAD", "弗吉尼亚|維吉尼亞|Virginia"},
	{"US", "华盛顿", "Washington", 38.91, -77.04, "DCA", "", "華盛頓"},
	{"US", "纽约", "New York", 40.71, -74.01, "JFK EWR LGA", "JFK EWR NYC NY", "紐約|美东|美東"},
	{"US", "波士顿", "Boston", 42.36, -71.06, "BOS", "", "波士頓"},
	{"US", "水牛城", "Buffalo", 42.89, -78.88, "BUF", "", "布法罗|布法羅"},
	{"US", "檀香山", "Honolulu", 21.31, -157.86, "HNL", "HNL", "夏威夷|Hawaii"},
	{"CA", "多伦多", "Toronto", 43.65, -79.38, "YYZ", "YYZ", "多倫多"},
	{"CA", "温哥华", "Vancouver", 49.28, -123.12, "YVR", "YVR", "溫哥華"},
	{"CA", "蒙特利尔", "Montreal", 45.50, -73.57, "YUL", "YUL", "蒙特利爾|蒙特婁|Montréal"},
	{"MX", "墨西哥城", "Mexico City", 19.43, -99.13, "MEX", "", ""},
	{"BR", "圣保罗", "São Paulo", -23.55, -46.63, "GRU", "GRU", "聖保羅"},
	{"BR", "里约热内卢", "Rio de Janeiro", -22.91, -43.17, "GIG", "", "里約熱內盧|里约|里約"},
	{"AR", "布宜诺斯艾利斯", "Buenos Aires", -34.60, -58.38, "EZE", "", ""},
	{"CL", "圣地亚哥", "Santiago", -33.45, -70.67, "SCL", "", "聖地亞哥"},
	{"CO", "波哥大", "Bogotá", 4.71, -74.07, "BOG", "", ""},
	{"PE", "利马", "Lima", -12.05, -77.04, "LIM", "", "利馬"},

	// Africa
	{"ZA", "约翰内斯堡", "Johannesburg", -26.20, 28.05, "JNB", "", "約翰內斯堡"},
	{"ZA", "开普敦", "Cape Town", -33.92, 18.42, "CPT", "", "開普敦"},
	{"EG", "开罗", "Cairo", 30.04, 31.24, "CAI", "", "開羅"},
	{"NG", "拉各斯", "Lagos", 6.52, 3.38, "LOS", "", ""},
	{"KE", "内罗毕", "Nairobi", -1.29, 36.82, "NBO", "", "內羅畢|奈洛比"},
	{"MA", "卡萨布兰卡", "Casablanca", 33.57, -7.59, "CMN", "", "卡薩布蘭卡"},
}

// Relay lines are often named by one character for each end, as 沪日 for Shanghai to Japan.
// relayEntries are the mainland cities and provinces such a line enters at, relayExits the
// countries it leaves at.
const relayEntries = "沪深广京杭穗莞苏浙粤闽川渝蓉鲁甬"

var relayExits = map[rune]string{
	'港': "HK", '台': "TW", '日': "JP", '韩': "KR", '新': "SG",
	'美': "US", '加': "CA", '英': "GB", '德': "DE", '法': "FR",
	'荷': "NL", '俄': "RU", '土': "TR", '澳': "AU", '印': "IN",
	'泰': "TH", '越': "VN", '菲': "PH",
}

// lowerCaseWords are code words that, written in small letters, are more likely English: they
// name a place only in capitals, even in a name written all in small letters.
var lowerCaseWords = map[string]bool{"in": true, "it": true, "my": true, "be": true, "la": true, "sea": true}

// relayMarks follow the name of a place a line is only relayed through, as 香港中转.
var relayMarks = []string{"中转", "中轉", "中继", "中繼", "转发", "轉發", "入口"}

// falseFriends are phrases that spell a place's name across other words, as 这里加速 spells 里加
// (Riga): a name found inside one of them is not a place.
var falseFriends = []string{"这里加", "里加速", "里加入", "里加群", "今日本", "万象更新"}
