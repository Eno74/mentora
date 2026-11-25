package llm

// EstimateTokens is a deliberately high guess at how many tokens text costs as
// model input. No tokenizer is linked in and each provider has its own, so
// planning uses one conservative rule: 2.5 ASCII bytes per token (Anthropic
// documents about 2.5 characters per token on its current tokenizer) and one
// token per other rune (DeepSeek documents about 0.6 per CJK character).
// Overestimating only splits long input into more parts.
func EstimateTokens(text string) int {
	ascii, other := 0, 0
	for _, r := range text {
		if r < 0x80 {
			ascii++
		} else {
			other++
		}
	}
	return (ascii*2+4)/5 + other
}
