package bot

import (
	"fmt"
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Mention 描述一条结构化 @ 提及在正文中的偏移与目标用户标识。
type Mention struct {
	Username   string // Telegram @username（可带或不带 @）
	Name       string // 展示名称
	ExternalID string // Telegram 数字用户 ID（存在时生成 tg://user?id=... 提醒链接）
	Offset     int    // 在正文中的 UTF-16 起始偏移
	Length     int    // 在正文中的 UTF-16 长度；<=0 表示未内嵌，拼接在正文前
}

// markdownEngine 是启用 CommonMark 与 GFM 扩展的共享解析器。
var markdownEngine = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
)

// IsSafeURL 报告 raw 是否为允许输出的链接地址（相对路径/锚点，或 http/https/mailto/tel 与 extraSchemes 协议）。
func IsSafeURL(raw string, extraSchemes ...string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "#") || (strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//")) {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme == "" {
		return false
	}
	switch scheme {
	case "http", "https", "mailto", "tel":
		return true
	}
	for _, extra := range extraSchemes {
		if strings.ToLower(strings.TrimSpace(extra)) == scheme && scheme != "" {
			return true
		}
	}
	return false
}

// MentionDisplayLabel 返回结构化提及的展示标签（优先 @username，其次 @name 与 @external_id）。
func MentionDisplayLabel(m Mention) string {
	if uname := strings.TrimPrefix(strings.TrimSpace(m.Username), "@"); uname != "" {
		return "@" + uname
	}
	if name := strings.TrimSpace(m.Name); name != "" {
		return "@" + name
	}
	if ext := strings.TrimSpace(m.ExternalID); ext != "" {
		return "@" + ext
	}
	return ""
}

// FormatMentionHTML 将结构化提及渲染为 Telegram HTML；具有合法数字 ExternalID 时返回 tg://user?id= 链接。
func FormatMentionHTML(m Mention, label string) (string, bool) {
	extID := strings.TrimSpace(m.ExternalID)
	if uid, err := strconv.ParseInt(extID, 10, 64); err == nil && uid > 0 {
		return fmt.Sprintf(`<a href="tg://user?id=%s">%s</a>`, html.EscapeString(extID), html.EscapeString(label)), true
	}
	return html.EscapeString(label), false
}

// UTF16Len 计算字符串在 Telegram 长度规则下占用的 UTF-16 code unit 数量。
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// UTF16ByteSpan 将 UTF-16 偏移与长度换算为字符串 s 的起止字节下标。
func UTF16ByteSpan(s string, offset, length int) (int, int, bool) {
	if offset < 0 || length <= 0 {
		return 0, 0, false
	}
	targetEnd := offset + length
	u16Pos := 0
	startByte, endByte := -1, -1
	for i, r := range s {
		if u16Pos == offset && startByte < 0 {
			startByte = i
		}
		u16Pos += utf16.RuneLen(r)
		if u16Pos == targetEnd && startByte >= 0 {
			endByte = i + len(string(r))
			break
		}
		if u16Pos > targetEnd {
			return 0, 0, false
		}
	}
	if startByte < 0 || endByte < 0 {
		return 0, 0, false
	}
	return startByte, endByte, true
}

// UTF16Slice 按 Telegram 实体使用的 UTF-16 偏移与长度切出对应子串。
func UTF16Slice(s string, offset, length int) string {
	if offset < 0 || length <= 0 {
		return ""
	}
	endTarget := offset + length
	pos := 0
	startByte, endByte := -1, -1
	for i, r := range s {
		if pos == offset && startByte < 0 {
			startByte = i
		}
		pos += utf16.RuneLen(r)
		if pos >= endTarget && startByte >= 0 {
			endByte = i + len(string(r))
			break
		}
	}
	if startByte < 0 {
		return ""
	}
	if endByte < 0 {
		endByte = len(s)
	}
	return s[startByte:endByte]
}

// VisibleText 计算附带未内嵌 @ 提及前缀后实际计入 Telegram 长度校验的可见纯文本。
func VisibleText(text string, mentions []Mention) string {
	var parts []string
	for _, m := range mentions {
		if m.Length > 0 {
			if _, _, ok := UTF16ByteSpan(text, m.Offset, m.Length); ok {
				continue
			}
		}
		if label := MentionDisplayLabel(m); label != "" {
			parts = append(parts, label)
		}
	}
	if len(parts) == 0 {
		return text
	}
	prefix := strings.Join(parts, " ")
	if text == "" {
		return prefix
	}
	return prefix + " " + text
}

// FormatText 在携带结构化 @ 提及列表时生成 Telegram HTML 文本（tg://user?id=... 触发真实群提醒），
// 已内嵌偏移区间的按原位置替换为 HTML 标签，未内嵌的正文前补全标签；无 HTML 标签时返回纯文本。
func FormatText(text string, mentions []Mention) (string, string) {
	if len(mentions) == 0 {
		return text, ""
	}
	type inlineSpan struct {
		start int
		end   int
		html  string
	}
	var prefixHTML []string
	var inline []inlineSpan
	hasHTML := false
	for _, m := range mentions {
		if m.Length > 0 {
			sb, eb, ok := UTF16ByteSpan(text, m.Offset, m.Length)
			if ok {
				frag, isLink := FormatMentionHTML(m, text[sb:eb])
				if isLink {
					hasHTML = true
				}
				inline = append(inline, inlineSpan{start: sb, end: eb, html: frag})
				continue
			}
		}
		label := MentionDisplayLabel(m)
		if label == "" {
			continue
		}
		frag, isLink := FormatMentionHTML(m, label)
		if isLink {
			hasHTML = true
		}
		prefixHTML = append(prefixHTML, frag)
	}
	if len(inline) == 0 && len(prefixHTML) == 0 {
		return text, ""
	}
	slices.SortFunc(inline, func(a, b inlineSpan) int {
		return a.start - b.start
	})
	if !hasHTML {
		if len(prefixHTML) == 0 {
			return text, ""
		}
		prefix := VisibleText("", mentions)
		if text == "" {
			return prefix, ""
		}
		return prefix + " " + text, ""
	}
	var body strings.Builder
	cursor := 0
	for _, sp := range inline {
		if sp.start < cursor {
			continue
		}
		body.WriteString(html.EscapeString(text[cursor:sp.start]))
		body.WriteString(sp.html)
		cursor = sp.end
	}
	body.WriteString(html.EscapeString(text[cursor:]))

	prefix := strings.Join(prefixHTML, " ")
	bodyStr := body.String()
	switch {
	case prefix != "" && bodyStr != "":
		return prefix + " " + bodyStr, "HTML"
	case prefix != "":
		return prefix, "HTML"
	default:
		return bodyStr, "HTML"
	}
}

// SplitText 按 UTF-16 单元上限拆分长文本，首片使用 firstMax，其余使用 nextMax，尽量在空白处断开。
func SplitText(text string, firstMax, nextMax int) []string {
	if text == "" {
		return []string{""}
	}
	var out []string
	limit := firstMax
	for len(text) > 0 {
		if UTF16Len(text) <= limit {
			out = append(out, text)
			break
		}
		units := 0
		cutByte := 0
		lastSpaceByte := -1
		for idx, r := range text {
			ru := utf16.RuneLen(r)
			if units+ru > limit {
				break
			}
			units += ru
			cutByte = idx + len(string(r))
			if unicode.IsSpace(r) {
				lastSpaceByte = cutByte
			}
		}
		if lastSpaceByte > 0 {
			cutByte = lastSpaceByte
		} else if cutByte == 0 {
			_, cutByte = utf8.DecodeRuneInString(text)
		}
		part := strings.TrimRightFunc(text[:cutByte], unicode.IsSpace)
		if part == "" {
			part = text[:cutByte]
		}
		out = append(out, part)
		text = strings.TrimLeftFunc(text[cutByte:], unicode.IsSpace)
		limit = nextMax
	}
	return out
}

// FormatMarkdown 将 CommonMark + GFM Markdown 正文编译为 Telegram Bot API 合法的 HTML 子集，
// 并将未内嵌的结构化 @ 提及前缀以 tg://user?id=... 形式拼接在正文前。
func FormatMarkdown(src string, mentions []Mention) (string, string) {
	body := CompileHTML(src)
	var prefixHTML []string
	for _, m := range mentions {
		label := MentionDisplayLabel(m)
		if label == "" {
			continue
		}
		frag, _ := FormatMentionHTML(m, label)
		prefixHTML = append(prefixHTML, frag)
	}
	prefix := strings.Join(prefixHTML, " ")
	switch {
	case prefix != "" && body != "":
		return prefix + " " + body, "HTML"
	case prefix != "":
		return prefix, "HTML"
	case body != "":
		return body, "HTML"
	default:
		return "", ""
	}
}

// CompileHTML 遍历 goldmark AST，将标题、列表、任务清单、表格、引用、代码块与行内格式编译为安全 Telegram HTML。
func CompileHTML(src string) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	raw := []byte(src)
	doc := markdownEngine.Parser().Parse(text.NewReader(raw))
	var c tgHTMLCompiler
	c.writeBlockChildren(doc, raw)
	return strings.TrimSpace(c.sb.String())
}

// tgHTMLCompiler 将 goldmark AST 顺序转换为 Telegram Bot API 支持的 HTML 标签集合。
type tgHTMLCompiler struct {
	sb strings.Builder
}

// ensureParagraphBreak 在已输出块级内容后补足段落空行，保持可读排版。
func (c *tgHTMLCompiler) ensureParagraphBreak() {
	s := c.sb.String()
	if s == "" || strings.HasSuffix(s, "\n\n") {
		return
	}
	if strings.HasSuffix(s, "\n") {
		c.sb.WriteByte('\n')
		return
	}
	c.sb.WriteString("\n\n")
}

// writeBlockChildren 依次渲染块级节点的子节点。
func (c *tgHTMLCompiler) writeBlockChildren(n ast.Node, src []byte) {
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		c.writeBlock(child, src)
	}
}

// writeBlock 渲染单个块级节点为 Telegram HTML。
func (c *tgHTMLCompiler) writeBlock(n ast.Node, src []byte) {
	switch node := n.(type) {
	case *ast.Heading:
		c.ensureParagraphBreak()
		c.sb.WriteString("<b>")
		c.writeInlineChildren(node, src)
		c.sb.WriteString("</b>\n\n")

	case *ast.Paragraph:
		c.ensureParagraphBreak()
		c.writeInlineChildren(node, src)
		c.sb.WriteString("\n\n")

	case *ast.TextBlock:
		c.writeInlineChildren(node, src)
		c.sb.WriteByte('\n')

	case *ast.Blockquote:
		c.ensureParagraphBreak()
		var inner tgHTMLCompiler
		inner.writeBlockChildren(node, src)
		if body := strings.TrimSpace(inner.sb.String()); body != "" {
			c.sb.WriteString("<blockquote>")
			c.sb.WriteString(body)
			c.sb.WriteString("</blockquote>\n\n")
		}

	case *ast.FencedCodeBlock:
		c.ensureParagraphBreak()
		lang := strings.TrimSpace(string(node.Language(src)))
		var code strings.Builder
		for i := range node.Lines().Len() {
			seg := node.Lines().At(i)
			code.Write(seg.Value(src))
		}
		if lang != "" {
			c.sb.WriteString(`<pre><code class="language-`)
			c.sb.WriteString(html.EscapeString(lang))
			c.sb.WriteString(`">`)
			c.sb.WriteString(html.EscapeString(strings.TrimRight(code.String(), "\n")))
			c.sb.WriteString("</code></pre>\n\n")
		} else {
			c.sb.WriteString("<pre>")
			c.sb.WriteString(html.EscapeString(strings.TrimRight(code.String(), "\n")))
			c.sb.WriteString("</pre>\n\n")
		}

	case *ast.CodeBlock:
		c.ensureParagraphBreak()
		var code strings.Builder
		for i := range node.Lines().Len() {
			seg := node.Lines().At(i)
			code.Write(seg.Value(src))
		}
		c.sb.WriteString("<pre>")
		c.sb.WriteString(html.EscapeString(strings.TrimRight(code.String(), "\n")))
		c.sb.WriteString("</pre>\n\n")

	case *ast.List:
		c.ensureParagraphBreak()
		c.writeList(node, src, 0)
		c.sb.WriteByte('\n')

	case *ast.ThematicBreak:
		c.ensureParagraphBreak()
		c.sb.WriteString("———\n\n")

	case *east.Table:
		c.ensureParagraphBreak()
		c.writeTable(node, src)
		c.sb.WriteByte('\n')

	case *ast.HTMLBlock:
		// Telegram 不支持任意 HTML 块标签，按安全要求忽略原始 HTML 块。
	default:
		c.writeBlockChildren(node, src)
	}
}

// writeList 递归渲染有序/无序及嵌套列表，使用缩进与项目符号表达层级。
func (c *tgHTMLCompiler) writeList(list *ast.List, src []byte, depth int) {
	indent := strings.Repeat("  ", depth)
	index := list.Start
	if index <= 0 {
		index = 1
	}
	for item := list.FirstChild(); item != nil; item = item.NextSibling() {
		li, ok := item.(*ast.ListItem)
		if !ok {
			continue
		}
		prefix := "• "
		if list.IsOrdered() {
			prefix = strconv.Itoa(index) + ". "
			index++
		}
		c.sb.WriteString(indent)
		c.sb.WriteString(prefix)
		firstInline := true
		for child := li.FirstChild(); child != nil; child = child.NextSibling() {
			if sub, isSub := child.(*ast.List); isSub {
				if !strings.HasSuffix(c.sb.String(), "\n") {
					c.sb.WriteByte('\n')
				}
				c.writeList(sub, src, depth+1)
				continue
			}
			if !firstInline {
				c.sb.WriteString(indent)
				c.sb.WriteString("  ")
			}
			firstInline = false
			switch blk := child.(type) {
			case *ast.Paragraph, *ast.TextBlock:
				c.writeInlineChildren(blk, src)
				c.sb.WriteByte('\n')
			default:
				var sub tgHTMLCompiler
				sub.writeBlock(blk, src)
				c.sb.WriteString(strings.TrimSpace(sub.sb.String()))
				c.sb.WriteByte('\n')
			}
		}
		if firstInline {
			c.sb.WriteByte('\n')
		}
	}
}

// writeTable 将 GFM 表格转换为 Telegram 等宽代码块（<pre>）或简洁键值对行，避免竖线排版错乱。
func (c *tgHTMLCompiler) writeTable(tbl *east.Table, src []byte) {
	var rows [][]string
	for r := tbl.FirstChild(); r != nil; r = r.NextSibling() {
		var cells []string
		for cell := r.FirstChild(); cell != nil; cell = cell.NextSibling() {
			var cellBuf tgHTMLCompiler
			cellBuf.writeInlinePlain(cell, src)
			cells = append(cells, strings.TrimSpace(cellBuf.sb.String()))
		}
		if len(cells) > 0 {
			rows = append(rows, cells)
		}
	}
	if len(rows) == 0 {
		return
	}
	c.sb.WriteString("<pre>")
	for i, row := range rows {
		if i > 0 {
			c.sb.WriteByte('\n')
		}
		c.sb.WriteString(html.EscapeString(strings.Join(row, " | ")))
		if i == 0 && len(rows) > 1 {
			c.sb.WriteString("\n---")
		}
	}
	c.sb.WriteString("</pre>\n")
}

// writeInlineChildren 依次渲染行内节点为安全 Telegram HTML。
func (c *tgHTMLCompiler) writeInlineChildren(n ast.Node, src []byte) {
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		c.writeInline(child, src)
	}
}

// writeInline 渲染单个行内节点，所有文本内容均经 html.EscapeString 转义。
func (c *tgHTMLCompiler) writeInline(n ast.Node, src []byte) {
	switch node := n.(type) {
	case *ast.Text:
		c.sb.WriteString(html.EscapeString(string(node.Segment.Value(src))))
		if node.HardLineBreak() || node.SoftLineBreak() {
			c.sb.WriteByte('\n')
		}
	case *ast.String:
		c.sb.WriteString(html.EscapeString(string(node.Value)))
	case *ast.CodeSpan:
		c.sb.WriteString("<code>")
		c.writeInlinePlain(node, src)
		c.sb.WriteString("</code>")
	case *ast.Emphasis:
		tag := "i"
		if node.Level >= 2 {
			tag = "b"
		}
		c.sb.WriteString("<" + tag + ">")
		c.writeInlineChildren(node, src)
		c.sb.WriteString("</" + tag + ">")
	case *east.Strikethrough:
		c.sb.WriteString("<s>")
		c.writeInlineChildren(node, src)
		c.sb.WriteString("</s>")
	case *east.TaskCheckBox:
		if node.IsChecked {
			c.sb.WriteString("☑ ")
		} else {
			c.sb.WriteString("☐ ")
		}
	case *ast.Link:
		dest := string(node.Destination)
		if IsSafeURL(dest, "tg") {
			c.sb.WriteString(`<a href="`)
			c.sb.WriteString(html.EscapeString(dest))
			c.sb.WriteString(`">`)
			c.writeInlineChildren(node, src)
			c.sb.WriteString("</a>")
		} else {
			c.writeInlineChildren(node, src)
		}
	case *ast.AutoLink:
		dest := string(node.URL(src))
		label := string(node.Label(src))
		if IsSafeURL(dest, "tg") {
			c.sb.WriteString(`<a href="`)
			c.sb.WriteString(html.EscapeString(dest))
			c.sb.WriteString(`">`)
			c.sb.WriteString(html.EscapeString(label))
			c.sb.WriteString("</a>")
		} else {
			c.sb.WriteString(html.EscapeString(label))
		}
	case *ast.Image:
		var alt tgHTMLCompiler
		alt.writeInlinePlain(node, src)
		label := strings.TrimSpace(alt.sb.String())
		dest := string(node.Destination)
		if label == "" {
			label = dest
		}
		if IsSafeURL(dest) {
			c.sb.WriteString(`<a href="`)
			c.sb.WriteString(html.EscapeString(dest))
			c.sb.WriteString(`">`)
			c.sb.WriteString(html.EscapeString(label))
			c.sb.WriteString("</a>")
		} else if label != "" {
			c.sb.WriteString(html.EscapeString(label))
		}
	case *ast.RawHTML:
		// 忽略原始行内 HTML 标签，避免 Telegram 解析错误与标签注入。
	default:
		c.writeInlineChildren(node, src)
	}
}

// writeInlinePlain 将行内节点展开为经 HTML 转义的纯文本（用于 <code> 与表格单元格）。
func (c *tgHTMLCompiler) writeInlinePlain(n ast.Node, src []byte) {
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		switch node := child.(type) {
		case *ast.Text:
			c.sb.WriteString(html.EscapeString(string(node.Segment.Value(src))))
		case *ast.String:
			c.sb.WriteString(html.EscapeString(string(node.Value)))
		default:
			c.writeInlinePlain(node, src)
		}
	}
}
