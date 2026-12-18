package chat

import (
	"encoding/xml"
	"io"
	"slices"
	"strings"

	"github.com/onix-engine/onix/html/css"
	"github.com/onix-engine/onix/scene/node"
)

// Resolve embedded element, class and ID rules before replacing text with
// paths. Only local declarations are read. No external stylesheets or fonts.
type svgStylesheet struct {
	rules    []svgRule
	expanded int
}

type svgRule struct {
	selector css.Selector
	priority css.Specificity
	style    string
}

func (sheet *svgStylesheet) parse(source string) error {
	if !strings.Contains(source, "<style") {
		return nil
	}
	var rules []svgRule
	d := xml.NewDecoder(strings.NewReader(source))
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return appError("workspace.svgInvalid")
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "style" {
			continue
		}
		var text string
		if err := d.DecodeElement(&text, &start); err != nil {
			return appError("workspace.svgInvalid")
		}
		parsed, err := css.Parse(text)
		if err != nil {
			continue
		}
		for _, rule := range parsed.Rules {
			if len(rule.Conditions) != 0 {
				continue
			}
			var style strings.Builder
			for _, decl := range rule.Declarations {
				style.WriteString(decl.Property + ":" + decl.Value + ";")
			}
			for _, selector := range rule.Selectors {
				if len(selector.Parts) != 1 {
					continue
				}
				if len(rules) >= 512 {
					return appError("workspace.svgTooLarge")
				}
				rules = append(rules, svgRule{selector, css.CalculateSpecificity(selector), style.String()})
			}
		}
	}
	slices.SortStableFunc(rules, func(a, b svgRule) int {
		if a.priority.ID != b.priority.ID {
			return a.priority.ID - b.priority.ID
		}
		if a.priority.Class != b.priority.Class {
			return a.priority.Class - b.priority.Class
		}
		return a.priority.Tag - b.priority.Tag
	})
	sheet.rules = rules
	return nil
}

func (sheet *svgStylesheet) apply(t *xml.StartElement) error {
	if len(sheet.rules) == 0 {
		return nil
	}
	n := node.NewElement(t.Name.Local)
	for _, a := range t.Attr {
		n.SetAttr(a.Name.Local, a.Value)
	}
	var style strings.Builder
	for _, rule := range sheet.rules {
		if css.Match(rule.selector, n) {
			style.WriteString(rule.style)
			sheet.expanded += len(rule.style)
			if sheet.expanded > 4<<20 {
				return appError("workspace.svgTooLarge")
			}
		}
	}
	if style.Len() > 0 {
		for i, a := range t.Attr {
			if a.Name.Local == "style" {
				style.WriteString(a.Value)
				t.Attr[i].Value = style.String()
				return nil
			}
		}
		t.Attr = append(t.Attr, xml.Attr{Name: xml.Name{Local: "style"}, Value: style.String()})
	}
	return nil
}
