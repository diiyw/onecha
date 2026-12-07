package chat

import (
	"bytes"
	"net/url"
	"strconv"
	"strings"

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
	var markup bytes.Buffer
	if err := chatMarkdown.Convert([]byte(source), &markup); err != nil {
		target.SetText(source)
		return
	}
	root, err := parse.ParseTree("<div>" + markup.String() + "</div>")
	if err != nil || len(root.Children) == 0 {
		target.SetText(source)
		return
	}
	templates := m.template("tpl-markdown")
	body := m.template("md-body").Clone()
	body.RemoveAttribute("id")
	appendMarkdownChildren(templates, body, root.Children[0])
	target.Clear()
	if !target.Append(body) {
		target.SetText(source)
	}
}

func appendMarkdownChildren(templates, parent module.HTMLNode, source *uinode.Node) {
	if len(source.Children) == 1 && source.Children[0].Type == uinode.TextNode {
		parent.SetText(source.Children[0].Data)
		return
	}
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
			if alignment := child.AttrValue("style"); alignment == "text-align:left" || alignment == "text-align:center" || alignment == "text-align:right" {
				node.SetAttribute("style", alignment)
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
			node.SetText(label)
		} else {
			appendMarkdownChildren(templates, node, child)
		}
	}
}
