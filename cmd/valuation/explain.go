package valuation

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/alwqx/sec/aitool"
	"github.com/alwqx/sec/cmd/internal/aicli"
	"github.com/alwqx/sec/config"
	"github.com/alwqx/sec/llm"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/utils"
	shared "github.com/alwqx/sec/valuation"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// openExplainer 按 --ai 创建估值解读用的客户端，不写时用 default，同时返回读到的配置，美股估值复用。
// 在请求估值数据之前调用，配置有问题时不发请求。测试时替换。
var openExplainer = func(cmd *cobra.Command) (*llm.ValuationExplainer, *config.Config, error) {
	setup, err := aicli.Open(cmd, "valuation")
	if err != nil {
		return nil, nil, err
	}
	return &llm.ValuationExplainer{Client: setup.Client, Model: setup.Model, CacheDir: setup.CacheDir}, setup.Config, nil
}

// explainInput 是 get_valuation 的参数：代码和用户改过的 DCF 参数。没改的参数不写，和默认参数共用缓存。
func explainInput(cmd *cobra.Command, code string) (json.RawMessage, error) {
	input := map[string]any{"code": code}
	for flag, key := range map[string]string{
		"growth-rate": "growth", "terminal-growth": "terminal_growth", "margin-of-safety": "margin_of_safety",
	} {
		if cmd.Flags().Changed(flag) {
			input[key], _ = cmd.Flags().GetFloat64(flag)
		}
	}
	if cmd.Flags().Changed("wacc") {
		text, _ := cmd.Flags().GetString("wacc")
		mode, value, err := parseWACC(text)
		if err != nil {
			return nil, err
		}
		if mode == shared.WACCTreasury {
			input["wacc_source"] = shared.WACCTreasury
		} else {
			input["wacc"] = value
		}
	}
	if cmd.Flags().Changed("dcf-base") {
		input["dcf_base"], _ = cmd.Flags().GetString("dcf-base")
	}
	return json.Marshal(input)
}

// explain 用已经算好的估值生成解读，不再请求一次估值数据。asJSON 时只输出解读。
// 在副本上设置 Fetch，不改调用方的 explainer。
func explain(ctx context.Context, out io.Writer, explainer *llm.ValuationExplainer, input json.RawMessage, sec *sina.BasicSecurity, r *shared.Result, asJSON bool) error {
	e := *explainer
	e.Fetch = func(context.Context, json.RawMessage) (*aitool.Result, error) {
		return aitool.ValuationResult(sec, r), nil
	}
	explanation, err := e.Explain(ctx, input)
	if err != nil {
		return aicli.Error("估值解读", err)
	}
	if asJSON {
		return utils.PrintJSON(out, explanation)
	}
	printExplanation(out, explanation)
	return nil
}

func printExplanation(out io.Writer, x *llm.Explanation) {
	source := fmt.Sprintf("模型 %s，配置 %s", x.Model, x.Profile)
	if x.Cached {
		source += fmt.Sprintf("，%s 生成的缓存", x.CreatedAt.Local().Format(utils.StandardTimeLayout))
	}
	fmt.Fprintf(out, "【AI 解读】%s\n\n%s\n\n", source, x.Text)
	printExplanationFooter(out, x)
}

func printExplanationFooter(out io.Writer, x *llm.Explanation) {
	if x.Truncated {
		hint := x.TruncationHint
		if hint == "" {
			hint = "。"
		}
		fmt.Fprintf(out, "注意: 输出达到上限，解读不完整%s\n", hint)
	}
	warnings := x.Check.Warnings()
	switch {
	case len(warnings) > 0:
	case x.Check.Numbers == 0:
		fmt.Fprintln(out, "核对: 回答里没有数字，未核对")
	default:
		fmt.Fprintf(out, "核对: %d 个数字都能在数据中找到\n", x.Check.Numbers)
	}
	for _, warning := range warnings {
		fmt.Fprintf(out, "核对: %s\n", warning)
	}
	fmt.Fprintf(out, "\n%s\n\n", x.Disclaimer)
}

func terminalOutput(out io.Writer) bool {
	f, ok := out.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// 交互终端逐段输出正文，完成后才显示核对结论；管道和 --json 仍用完整结果。
func explainStreaming(ctx context.Context, out io.Writer, explainer *llm.ValuationExplainer, input json.RawMessage, sec *sina.BasicSecurity, r *shared.Result) error {
	e := *explainer
	e.Fetch = func(context.Context, json.RawMessage) (*aitool.Result, error) {
		return aitool.ValuationResult(sec, r), nil
	}
	wroteText := false
	x, err := e.ExplainStream(ctx, input, func(event llm.ExplanationEvent) error {
		switch event.Type {
		case "meta":
			state := "生成中的正文尚未完成核对"
			if event.Meta.Cached {
				state = "已核对的缓存解读"
			}
			_, err := fmt.Fprintf(out, "【AI 解读】模型 %s，配置 %s；%s\n%s\n\n", event.Meta.Model, event.Meta.Profile, state, event.Meta.Disclaimer)
			return err
		case "delta":
			wroteText = true
			_, err := io.WriteString(out, event.Text)
			return err
		}
		return nil
	})
	if err != nil {
		if wroteText {
			fmt.Fprintln(out, "\n注意：以上为未完成核对的草稿。")
		}
		return aicli.Error("估值解读", err)
	}
	if !wroteText {
		if _, err := io.WriteString(out, x.Text); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "\n\n模型 %s，配置 %s", x.Model, x.Profile)
	if x.Cached {
		fmt.Fprintf(out, "，%s 生成的缓存", x.CreatedAt.Local().Format(utils.StandardTimeLayout))
	}
	fmt.Fprintln(out)
	printExplanationFooter(out, x)
	return nil
}
