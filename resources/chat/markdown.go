package chat

import (
	"bytes"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-icons/twemoji"
	"github.com/onix-engine/onix/html/parse"
	"github.com/onix-engine/onix/module"
	uinode "github.com/onix-engine/onix/scene/node"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
)

var chatMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(html.WithHardWraps()),
)

func markdownTree(source string) (*uinode.Node, error) {
	var markup bytes.Buffer
	data := []byte(source)
	doc := chatMarkdown.Parser().Parse(text.NewReader(data))
	// Goldmark strips file: hrefs. Preserve only the resource identifier for
	// local workspace resolution, without enabling unsafe HTML or navigation.
	if strings.Contains(source, "file://") {
		ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
			if entering {
				var dest []byte
				switch n := node.(type) {
				case *ast.Link:
					dest = n.Destination
				case *ast.AutoLink:
					dest = n.URL(data)
				}
				if bytes.HasPrefix(dest, []byte("file://")) {
					node.SetAttributeString("data-file-uri", dest)
				}
			}
			return ast.WalkContinue, nil
		})
	}
	if err := chatMarkdown.Renderer().Render(&markup, data, doc); err != nil {
		return nil, err
	}
	root, err := parse.ParseTree("<div>" + markup.String() + "</div>")
	if err != nil {
		return nil, err
	}
	if len(root.Children) == 0 {
		return nil, appError("workspace.noPreview")
	}
	return root.Children[0], nil
}

// Render through the retained surface so Markdown participates in the same
// layout and scroll container as attachments and the rest of the transcript.
func (m *Mod) renderMarkdown(target module.HTMLNode, source string) {
	m.renderMarkdownStream(target, source, nil, nil)
}

// Only a growing answer holds this state. Reparse the whole source because a
// later line can change an earlier block (e.g. a link definition or table).
// Keep the rendered prefix that still matches, including its selection text.
type markdownStream struct {
	body   module.HTMLNode
	root   *uinode.Node
	blocks []markdownBlock
	plain  string
}

type markdownBlock struct {
	row   module.HTMLNode
	index int // Child of the parsed root, including whitespace nodes.
	end   int // Byte offset in the plain text.
}

func sameMarkdownNode(a, b *uinode.Node) bool {
	if a.Type != b.Type || a.Data != b.Data || !a.EqualAttributes(b) || len(a.Children) != len(b.Children) {
		return false
	}
	for i, child := range a.Children {
		if !sameMarkdownNode(child, b.Children[i]) {
			return false
		}
	}
	return true
}

func (s *markdownStream) retain(templates module.HTMLNode, root *uinode.Node, plain *strings.Builder, links *workspaceLinks) int {
	start := 0
	old := s.root
	s.root = root
	if old == nil {
		return 0
	}
	for start < min(len(old.Children), len(root.Children)) && sameMarkdownNode(old.Children[start], root.Children[start]) {
		start++
	}
	for len(s.blocks) > 0 {
		last := len(s.blocks) - 1
		block := &s.blocks[last]
		if block.index < start {
			plain.WriteString(s.plain[:block.end])
			break
		}
		// Most tokens extend a paragraph. Keep its layout node alive.
		if block.index == start && start < len(root.Children) && old.Children[start].Data == "p" {
			p := root.Children[start]
			if p.Data == "p" && len(p.Children) == 1 && p.Children[0].Type == uinode.TextNode {
				if last > 0 {
					plain.WriteString(s.plain[:s.blocks[last-1].end])
				}
				appendMarkdownChildren(templates, block.row, p, plain, nil, links)
				plain.WriteString("\n\n")
				block.end = plain.Len()
				return start + 1
			}
		}
		block.row.Remove()
		*block = markdownBlock{}
		s.blocks = s.blocks[:last]
	}
	return start
}

func (m *Mod) renderMarkdownStream(target module.HTMLNode, source string, stream *markdownStream, links *workspaceLinks) {
	m.messageText[target] = source
	templates := m.template("tpl-markdown")
	root, err := markdownTree(source)
	if err != nil {
		if stream != nil {
			*stream = markdownStream{}
		}
		setMessageText(templates, target, source)
		return
	}
	var body module.HTMLNode
	if stream != nil && stream.root != nil {
		body = stream.body
	} else {
		body = m.template("md-body").Clone()
		body.RemoveAttribute("id")
		target.Clear()
		if !target.Append(body) {
			setMessageText(templates, target, source)
			return
		}
	}
	var plain strings.Builder
	appendMarkdownChildren(templates, body, root, &plain, stream, links)
	if stream != nil {
		stream.body, stream.plain = body, plain.String()
	}
	m.messageText[target] = strings.TrimRight(plain.String(), "\n\t")
}

func appendMarkdownChildren(templates, parent module.HTMLNode, source *uinode.Node, plain *strings.Builder, stream *markdownStream, links *workspaceLinks) {
	start := 0
	if stream != nil {
		start = stream.retain(templates, source, plain, links)
	} else if len(source.Children) == 1 && source.Children[0].Type == uinode.TextNode {
		links.setText(templates, parent, source.Children[0].Data)
		plain.WriteString(source.Children[0].Data)
		return
	}
	ordinal, _ := strconv.Atoi(source.AttrValue("start"))
	ordinal = max(1, ordinal)
	firstCell := true
	for i, child := range source.Children[start:] {
		var tag, label string
		switch child.Type {
		case uinode.TextNode:
			if strings.TrimSpace(child.Data) == "" && strings.Contains(child.Data, "\n") {
				continue
			}
			tag, label = "span", child.Data
		case uinode.ElementNode:
			tag = child.Data
			if tag == "input" && child.AttrValue("type") == "checkbox" {
				tag, label = "span", "☐"
				if _, checked := child.Attr("checked"); checked {
					label = "☑"
				}
			}
			if tag == "img" {
				tag, label = "span", child.AttrValue("alt")
			}
		default:
			continue
		}

		template, ok := templates.FindByID("md-" + tag)
		if !ok {
			continue
		}
		node := template.Clone()
		node.RemoveAttribute("id")
		childLinks := links
		switch tag {
		case "a":
			childLinks = nil
			href := child.AttrValue("href")
			if href == "" {
				href = child.AttrValue("data-file-uri")
			}
			if parsed, err := url.Parse(href); err == nil {
				if parsed.Scheme == "http" || parsed.Scheme == "https" || parsed.Scheme == "mailto" {
					node.SetAttribute("href", href)
				} else if links != nil {
					links.linkURL(node, parsed)
				}
			}
		case "pre":
			childLinks = nil
		case "code":
			childLinks = nil
			if links != nil && len(child.Children) == 1 && child.Children[0].Type == uinode.TextNode {
				name := child.Children[0].Data
				if strings.HasPrefix(name, "file://") {
					if parsed, err := url.Parse(name); err == nil {
						links.linkURL(node, parsed)
					}
				} else {
					links.link(node, links.lookup(name))
				}
			}
		case "ol":
			if start, err := strconv.Atoi(child.AttrValue("start")); err == nil {
				node.SetAttribute("start", strconv.Itoa(start))
			}
		case "td", "th":
			if !firstCell {
				plain.WriteByte('\t')
			}
			firstCell = false
			if alignment := child.AttrValue("style"); alignment == "text-align:left" || alignment == "text-align:center" || alignment == "text-align:right" {
				node.SetAttribute("style", alignment)
			}
		case "li":
			if source.Data == "ol" {
				plain.WriteString(strconv.Itoa(ordinal) + ". ")
				ordinal++
			} else {
				plain.WriteString("• ")
			}
		case "span":
			if child.Data == "input" && child.Type == uinode.ElementNode {
				node.SetAttribute("class", "task-marker")
			}
		}
		row := node
		if tag == "table" {
			wrapperTemplate, _ := templates.FindByID("md-table-scroll")
			wrapper := wrapperTemplate.Clone()
			wrapper.RemoveAttribute("id")
			wrapper.Append(node)
			row = wrapper
		}
		parent.Append(row)
		if tag == "span" {
			links.setText(templates, node, label)
			plain.WriteString(label)
		} else {
			appendMarkdownChildren(templates, node, child, plain, nil, childLinks)
		}
		switch tag {
		case "br", "li", "tr", "hr":
			plain.WriteByte('\n')
		case "p", "h1", "h2", "h3", "h4", "h5", "h6":
			plain.WriteString("\n\n")
		case "pre":
			plain.WriteByte('\n')
		}
		if stream != nil {
			stream.blocks = append(stream.blocks, markdownBlock{row: row, index: start + i, end: plain.Len()})
		}
	}
}

// Only the display tree contains images. The original Unicode sequence stays
// in the message and is also the image's accessible text.
func setMessageText(templates, parent module.HTMLNode, value string) {
	start, end := twemoji.Find(value, 0)
	if start < 0 {
		parent.SetText(value)
		return
	}
	parent.Clear()
	span, _ := templates.FindByID("md-span")
	emoji, _ := templates.FindByID("md-emoji")
	appendText := func(s string) {
		if s != "" {
			node := span.Clone()
			node.RemoveAttribute("id")
			node.SetAttribute("class", "emoji-adjacent")
			node.SetText(s)
			parent.Append(node)
		}
	}
	for start >= 0 {
		appendText(value[:start])
		sequence := value[start:end]
		node := emoji.Clone()
		node.RemoveAttribute("id")
		// Onix measures shrink-to-fit bubbles from descendant text, including
		// hidden text. Keep the sequence so image-only bubbles have a width.
		label, _ := node.FindByID("emoji-text")
		label.RemoveAttribute("id")
		label.SetText(sequence)
		img, _ := node.FindByID("emoji-image")
		img.RemoveAttribute("id")
		img.SetAttribute("src", emojiPrefix+twemoji.Lookup(sequence))
		img.SetAttribute("alt", sequence)
		parent.Append(node)
		value = value[end:]
		start, end = twemoji.Find(value, 0)
	}
	appendText(value)
}
