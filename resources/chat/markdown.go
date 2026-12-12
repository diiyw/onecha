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
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
)

var chatMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(html.WithHardWraps()),
)

// Render through the retained surface so Markdown participates in the same
// layout and scroll container as attachments and the rest of the transcript.
func (m *Mod) renderMarkdown(target module.HTMLNode, source string) {
	m.messageText[target] = source
	templates := m.template("tpl-markdown")
	var markup bytes.Buffer
	if err := chatMarkdown.Convert([]byte(source), &markup); err != nil {
		setMessageText(templates, target, source)
		return
	}
	root, err := parse.ParseTree("<div>" + markup.String() + "</div>")
	if err != nil || len(root.Children) == 0 {
		setMessageText(templates, target, source)
		return
	}
	body := m.template("md-body").Clone()
	body.RemoveAttribute("id")
	var plain strings.Builder
	appendMarkdownChildren(templates, body, root.Children[0], &plain)
	target.Clear()
	if !target.Append(body) {
		setMessageText(templates, target, source)
		return
	}
	m.messageText[target] = strings.TrimRight(plain.String(), "\n\t")
}

func appendMarkdownChildren(templates, parent module.HTMLNode, source *uinode.Node, plain *strings.Builder) {
	if len(source.Children) == 1 && source.Children[0].Type == uinode.TextNode {
		setMessageText(templates, parent, source.Children[0].Data)
		plain.WriteString(source.Children[0].Data)
		return
	}
	ordinal, _ := strconv.Atoi(source.AttrValue("start"))
	ordinal = max(1, ordinal)
	firstCell := true
	for _, child := range source.Children {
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
		switch tag {
		case "a":
			href := child.AttrValue("href")
			if parsed, err := url.Parse(href); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https" || parsed.Scheme == "mailto") {
				node.SetAttribute("href", href)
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
		if tag == "table" {
			wrapperTemplate, _ := templates.FindByID("md-table-scroll")
			wrapper := wrapperTemplate.Clone()
			wrapper.RemoveAttribute("id")
			wrapper.Append(node)
			parent.Append(wrapper)
		} else {
			parent.Append(node)
		}
		if tag == "span" {
			setMessageText(templates, node, label)
			plain.WriteString(label)
		} else {
			appendMarkdownChildren(templates, node, child, plain)
		}
		switch tag {
		case "br", "li", "tr", "hr":
			plain.WriteByte('\n')
		case "p", "h1", "h2", "h3", "h4", "h5", "h6":
			plain.WriteString("\n\n")
		case "pre":
			plain.WriteByte('\n')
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
