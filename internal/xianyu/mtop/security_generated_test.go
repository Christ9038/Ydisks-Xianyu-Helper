package mtop

import (
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"
)

// generatedCases 是每类随机文本的数量；种子固定，失败可稳定复现。
const generatedCases = 20000

// pickText 从 options 中随机取一项。
func pickText(random *rand.Rand, options ...string) string {
	return options[random.IntN(len(options))]
}

// randomWord 生成 2 至 9 位小写字母组成的单词，用于域名、路径与字段名，避免只覆盖人工想到的写法。
func randomWord(random *rand.Rand) string {
	// word 是逐位生成的单词。
	word := make([]byte, 2+random.IntN(8))
	// index 是当前字母位置。
	for index := range word {
		word[index] = byte('a' + random.IntN(26))
	}
	return string(word)
}

// randomVerificationLink 随机拼出提到 punish 的验证链接：协议、域名、路径、参数、大小写、编码层数与外层文本任意组合。
func randomVerificationLink(random *rand.Rand) string {
	// host 是可省略的域名，后缀不限于平台常见域名。
	host := ""
	if random.IntN(4) > 0 {
		host = randomWord(random) + "." + randomWord(random) + "." + pickText(random, "com", "cn", "net", "com.cn", "xyz", "invalid", randomWord(random))
		if random.IntN(5) == 0 {
			host += ":8443"
		}
		host = pickText(random, "https://", "http://", "//", "") + host
	}
	// path 是一至三段路径。
	path := ""
	for range 1 + random.IntN(3) {
		path += "/" + pickText(random, "iv", "_____tmd_____", "check.htm", randomWord(random), randomWord(random)+".html")
	}
	// link 按 punish 出现的位置分为路径与参数两种；参数名恰好是 punishId 时最容易与普通拒绝混淆。
	link := host + path
	if random.IntN(2) == 0 {
		link += "/" + pickText(random, "punish", "punish.htm", "Punish", "punish/"+randomWord(random), "punishPage", "punish_page.htm")
		if random.IntN(2) == 0 {
			link += "?" + randomWord(random) + "=1"
		}
	} else {
		link += "?" + pickText(random, "", randomWord(random)+"=1&") + pickText(random, "punishId", "punish_id", "PunishId", "punish") + "=" + pickText(random, "1", "", "abc")
	}
	switch random.IntN(6) {
	case 0:
		link = strings.ReplaceAll(link, "/", `\/`)
	case 1, 2:
		// 编码一至三层，模拟链接作为参数被逐层转义。
		for range 1 + random.IntN(3) {
			link = url.QueryEscape(link)
		}
	}
	return pickText(random, "", "请完成验证 ", `{"url":"`, "url=", "(") + link + pickText(random, "", " 后重试", `"}`, ")")
}

// randomPlainRejection 随机拼出只提到参数名 punishId 的普通拒绝：字段路径、并列字段、分隔符与说明任意组合，不含链接。
func randomPlainRejection(random *rand.Rand) string {
	// field 生成可带对象前缀的字段名。
	field := func(name string) string {
		// depth 是对象前缀层数。
		for depth := random.IntN(4); depth > 0; depth-- {
			name = randomWord(random) + "." + name
		}
		return name
	}
	// fields 是随机顺序的一至三个字段，其中一个是 punishId。
	fields := []string{field(pickText(random, "punishId", "punish_id", "PunishID", "punishIds"))}
	for range random.IntN(3) {
		fields = append(fields, field(pickText(random, randomWord(random), "itemId", "违规编号", "type")))
	}
	random.Shuffle(len(fields), func(left, right int) { fields[left], fields[right] = fields[right], fields[left] }) // left、right 是交换位置。
	return pickText(random, "", "参数", "参数错误：", "invalid param ", "[", "(") + strings.Join(fields, pickText(random, "/", " / ", "、", ",", " or ", "|")) +
		pickText(random, "", "无效", "为空/无效", " is null", " invalid.", " 不存在，请刷新", "]", ")", ":123", "=0", "?", " 100% 无效")
}

// TestViolationDetailFailureGenerated 用随机组合验证两条不变量：提到 punish 的验证链接一条都不能漏判，
// 只提到参数名的普通拒绝一条都不能误判为风控。文本由程序生成，用来发现人工列举想不到的写法。
func TestViolationDetailFailureGenerated(t *testing.T) {
	// random 使用固定种子。
	random := rand.New(rand.NewPCG(20261227, 246))
	// missed、mistaken 分别是漏判与误判数量。
	missed, mistaken := 0, 0
	for range generatedCases {
		// prefix 是随机错误码前缀。
		prefix := pickText(random, "FAIL_BIZ_PARAM_ERROR::", "FAIL_BIZ_PUNISH_NOT_EXIST::", "FAIL_SYS_ILLEGAL_PARAM::", "PARAM_ERROR::")
		// link 是带验证链接的标记。
		link := prefix + randomVerificationLink(random)
		if platformBlockKind(violationDetailFailureRet([]string{link})) != MTopErrorRiskVerification {
			if missed++; missed <= 15 {
				t.Errorf("漏判风控：%s", link)
			}
		}
		// plain 是只提到参数名的普通拒绝。
		plain := prefix + randomPlainRejection(random)
		if platformBlockKind(violationDetailFailureRet([]string{plain})) == MTopErrorRiskVerification {
			if mistaken++; mistaken <= 15 {
				t.Errorf("误判为风控：%s", plain)
			}
		}
	}
	if missed+mistaken > 0 {
		t.Fatalf("共生成 %d 组：漏判 %d，误判 %d", generatedCases, missed, mistaken)
	}
}
