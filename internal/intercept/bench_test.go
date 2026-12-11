package intercept

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/Mag1cFall/Antigravity2API/internal/antigravity"
	"github.com/Mag1cFall/Antigravity2API/internal/prompt"
	"github.com/Mag1cFall/Antigravity2API/rules"
)

// 请求路径上各阶段的 benchmark，用三种画像的合成请求：
// chat 是聊天客户端（系统提示与各轮都不长），agent 是编码代理（系统提示长，工具结果不参与扫描），mega 是把文件内容塞进 user 轮的客户端

var benchEnglish = strings.Fields(`the service reads request bodies and maps them to a canonical shape before sending upstream each message keeps its role and parts tool results stay nested under function results so the scanner only sees plain text turns a conversation holds the cascade identifier the trajectory identifier and the per turn local time stamps the composer renders the official sections with the device profile and appends the client prompt when the account lease is acquired the envelope is built and encoded before the request is written to the connection pool slots are released when the stream finishes or the context is cancelled by the watchdog timer`)

var benchChinese = []string{
	"服务在发送前把请求体改写成上游接受的形状", "每条消息保留各自的角色与内容块", "工具结果嵌在函数结果里不参与扫描",
	"会话记录保存级联标识与轨迹标识", "组合器按设备档案渲染官方段并接上客户端系统提示", "取得账户租约后组装信封并编码",
	"连接池的槽位在流结束或看门狗取消上下文时归还", "账户按优先级与配速参与调度", "首字等待超过阈值时发起备用请求",
	"请求账本按小时与本地日汇总用量", "被拒绝的请求不消耗上游额度", "签名在回传时按来源过滤并补回",
}

// benchProse 生成 size 字节左右的中英文短文
func benchProse(r *rand.Rand, size int) string {
	var builder strings.Builder
	for builder.Len() < size {
		if r.IntN(5) == 0 {
			for count := 4 + r.IntN(6); count > 0; count-- {
				builder.WriteString(benchChinese[r.IntN(len(benchChinese))])
				builder.WriteString("。")
			}
			builder.WriteString("\n")
			continue
		}
		for count := 8 + r.IntN(16); count > 0; count-- {
			builder.WriteString(benchEnglish[r.IntN(len(benchEnglish))])
			builder.WriteByte(' ')
		}
		builder.WriteString(".\n")
	}
	return builder.String()
}

// benchCode 生成 lines 行带围栏的类 Go 代码
func benchCode(r *rand.Rand, lines int) string {
	var builder strings.Builder
	builder.WriteString("```go\n")
	for index := 0; index < lines; index++ {
		switch r.IntN(4) {
		case 0:
			fmt.Fprintf(&builder, "func (s *service) step%d(ctx context.Context, request *Request) (*Result, error) {\n", index)
		case 1:
			fmt.Fprintf(&builder, "\tif value, ok := s.items[%d]; ok && len(value.Parts) > %d {\n", index, index%3)
		case 2:
			fmt.Fprintf(&builder, "\t\treturn nil, fmt.Errorf(\"step %d: %%w\", err)\n", index)
		default:
			fmt.Fprintf(&builder, "\t}\n}\nvar names%d = []string{\"alpha\", \"beta\", \"gamma\"}\n", index)
		}
	}
	builder.WriteString("```\n")
	return builder.String()
}

// benchTurn 生成一轮 user 消息，fenced 为真时带一段代码，偶尔带一段闭合提醒
func benchTurn(r *rand.Rand, size int, fenced bool) string {
	var builder strings.Builder
	if fenced {
		builder.WriteString(benchCode(r, 6+r.IntN(30)))
		builder.WriteString("\n")
	}
	builder.WriteString(benchProse(r, size))
	if r.IntN(3) == 0 {
		builder.WriteString("\n<system-reminder>\nThis is a reminder that the user may be away. Continue the task.\n</system-reminder>\n")
	}
	return builder.String()
}

// benchRequest 按 profile 生成一份请求的客户端系统提示与消息
func benchRequest(profile string) (string, []antigravity.Content) {
	r := rand.New(rand.NewPCG(7, 11))
	switch profile {
	case "chat":
		system := benchProse(r, 1500)
		var contents []antigravity.Content
		for index := 0; index < 12; index++ {
			contents = append(contents,
				antigravity.Content{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: benchTurn(r, 700, false)}}},
				antigravity.Content{Role: antigravity.RoleAssistant, Parts: []antigravity.Part{{Text: benchProse(r, 1800)}}},
			)
		}
		return system, contents
	case "agent":
		system := benchProse(r, 6000) + benchCode(r, 80) + benchProse(r, 3000) + benchCode(r, 60) + benchProse(r, 2000)
		var contents []antigravity.Content
		for index := 0; index < 40; index++ {
			contents = append(contents,
				antigravity.Content{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: benchTurn(r, 900, true)}}},
				antigravity.Content{Role: antigravity.RoleAssistant, Parts: []antigravity.Part{{Text: benchProse(r, 2500)}}},
				antigravity.Content{Role: antigravity.RoleUser, Parts: []antigravity.Part{{FunctionResult: &antigravity.FunctionResult{ID: fmt.Sprint(index), Content: []byte(`"` + benchProse(r, 8000) + `"`)}}}},
			)
		}
		return system, contents
	default:
		system := benchProse(r, 12000) + benchCode(r, 200) + benchProse(r, 5000)
		var contents []antigravity.Content
		for index := 0; index < 80; index++ {
			contents = append(contents,
				antigravity.Content{Role: antigravity.RoleUser, Parts: []antigravity.Part{{Text: benchTurn(r, 4500, true)}}},
				antigravity.Content{Role: antigravity.RoleAssistant, Parts: []antigravity.Part{{Text: benchProse(r, 1500)}}},
			)
		}
		return system, contents
	}
}

// benchProfiles 是全部画像
var benchProfiles = []string{"chat", "agent", "mega"}

// BenchmarkStages 逐阶段计时：删拒绝句、文本预处理、各关与整次检查；文本预处理按引擎当前的选项准备，各关与整次检查扫的是同一份文本
func BenchmarkStages(b *testing.B) {
	builtin, err := prompt.ParseRejected(string(rules.Rejected))
	if err != nil {
		b.Fatal(err)
	}
	// 生效的拒绝句规则取内置列表加出厂默认的自定义规则
	merged, err := prompt.ParseRejected(string(rules.Rejected), prompt.DefaultRejectedRules)
	if err != nil {
		b.Fatal(err)
	}
	prompt.SetRejected(merged)
	defer prompt.SetRejected(builtin)
	engine, err := Open(":memory:", DefaultPolicy())
	if err != nil {
		b.Fatal(err)
	}
	defer engine.Close()
	prepOpts := engine.hardRegex.prepareOptions()
	prepOpts.NSFWTurns = engine.nsfw.turnLimit()
	for _, profile := range benchProfiles {
		system, contents := benchRequest(profile)
		input := CheckInput{Model: "gemini-4-carbon", SanitizedSystem: system, SanitizedContents: contents, HasTools: profile != "chat"}
		prepared := PreparePromptWithOptions(system, contents, "", prepOpts)
		b.Run("scan/"+profile, func(b *testing.B) {
			for b.Loop() {
				prompt.Scan(system, contents)
			}
		})
		b.Run("prepare/"+profile, func(b *testing.B) {
			for b.Loop() {
				PreparePromptWithOptions(system, contents, "", prepOpts)
			}
		})
		b.Run("distill/"+profile, func(b *testing.B) {
			for b.Loop() {
				engine.distill.Match(prepared, input)
			}
		})
		b.Run("nsfw/"+profile, func(b *testing.B) {
			for b.Loop() {
				engine.nsfw.Match(prepared, input)
			}
		})
		b.Run("hard/"+profile, func(b *testing.B) {
			for b.Loop() {
				engine.hardRegex.Match(prepared)
			}
		})
		b.Run("check/"+profile, func(b *testing.B) {
			for b.Loop() {
				if _, err := engine.Check(input); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkSimilarity 拒答缓存为空与满载（一万条带签名）时的近似比对
func BenchmarkSimilarity(b *testing.B) {
	engine, err := Open(":memory:", DefaultPolicy())
	if err != nil {
		b.Fatal(err)
	}
	defer engine.Close()
	system, contents := benchRequest("agent")
	prepared := PreparePromptWithOptions(system, contents, "", DefaultPrepareOptions())
	b.Run("empty", func(b *testing.B) {
		for b.Loop() {
			engine.matchSimilarLocked(prepared, 0.9)
		}
	})
	r := rand.New(rand.NewPCG(3, 5))
	for index := 0; index < MaxActiveRefusals; index++ {
		engine.active = append(engine.active, &RefusalEntry{Fingerprint: fmt.Sprint(index), Track: TrackUser, sig: ComputeSignature(NormalizeText(benchProse(r, 1500)))})
	}
	b.Run("full", func(b *testing.B) {
		for b.Loop() {
			engine.matchSimilarLocked(prepared, 0.9)
		}
	})
}

// BenchmarkBase64Tokens 验证按串扫描找 Base64 串在正文与代码上都远便宜于对全文运行正则
func BenchmarkBase64Tokens(b *testing.B) {
	texts := []struct{ name, text string }{
		{"prose", benchProse(rand.New(rand.NewPCG(1, 2)), 110_000)},
		{"code", benchCode(rand.New(rand.NewPCG(2, 3)), 1_800)},
	}
	for _, item := range texts {
		b.Run(item.name+"/scan", func(b *testing.B) {
			for b.Loop() {
				findBase64Tokens(item.text, maxBase64Candidates)
			}
		})
		b.Run(item.name+"/regexp", func(b *testing.B) {
			for b.Loop() {
				base64TokenPattern.FindAllString(item.text, maxBase64Candidates)
			}
		})
	}
}
