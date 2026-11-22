package protocol

type EmojiEntry struct {
	Symbol string `json:"symbol"`
	Label  string `json:"label"`
}

var EmojiPalette = []EmojiEntry{
	{"👍", "赞"}, {"❤️", "喜欢"}, {"🎉", "庆祝"}, {"😂", "笑哭"}, {"👀", "关注"}, {"🚀", "火箭"},
	{"👏", "鼓掌"}, {"🔥", "火"}, {"🤔", "思考"}, {"✅", "完成"}, {"🙌", "举手"}, {"🙏", "感谢"},
	{"😀", "开心"}, {"😊", "微笑"}, {"🥰", "喜爱"}, {"😎", "酷"}, {"🤩", "惊喜"}, {"🥳", "派对"},
	{"😅", "汗颜"}, {"😭", "大哭"}, {"😮", "惊讶"}, {"💡", "想法"}, {"✨", "闪亮"}, {"💪", "加油"},
	{"👌", "好的"}, {"🤝", "握手"}, {"☕", "咖啡"}, {"🎨", "画画"}, {"🛠️", "工具"}, {"💯", "满分"},
}

var validEmojis = func() map[string]bool {
	m := make(map[string]bool, len(EmojiPalette))
	for _, e := range EmojiPalette {
		m[e.Symbol] = true
	}
	return m
}()

func IsValidEmoji(s string) bool {
	return validEmojis[s]
}
