package chat

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type uiLanguage string

const (
	chinese uiLanguage = "zh-CN"
	english uiLanguage = "en"
)

var languageOptions = []struct {
	language uiLanguage
	name     string
}{
	{chinese, "简体中文"},
	{english, "English"},
}

func (l uiLanguage) supported() bool {
	for _, option := range languageOptions {
		if l == option.language {
			return true
		}
	}
	return false
}

func (l uiLanguage) normalized() uiLanguage {
	if l.supported() {
		return l
	}
	return chinese
}

func (l uiLanguage) format(key string) string {
	message, ok := translations[key]
	if !ok {
		return key
	}
	if l == english && message.english != "" {
		return message.english
	}
	return message.chinese
}

func (l uiLanguage) text(key string, args ...any) string {
	format := l.format(key)
	if len(args) == 0 {
		return format
	}
	args = slices.Clone(args)
	for i, arg := range args {
		if err, ok := arg.(error); ok {
			args[i] = l.errorText(err)
		}
	}
	return fmt.Sprintf(format, args...)
}

func (m *Mod) tr(key string, args ...any) string {
	return m.settings.Language.text(key, args...)
}

func (m *Mod) count(key string, count int) string {
	if count == 1 {
		key += ".one"
	}
	return m.tr(key, count)
}

// Translatable errors keep their default message for logs and tool results,
// and render in the selected language at the UI boundary.
type translatedError struct {
	error
	key  string
	args []any
}

func appError(key string, args ...any) error {
	return &translatedError{fmt.Errorf(chinese.format(key), args...), key, args}
}

func (e *translatedError) Unwrap() error { return errors.Unwrap(e.error) }

func (l uiLanguage) errorText(err error) string {
	switch message := err.(type) {
	case *translatedError:
		args := make([]any, len(message.args))
		for i, arg := range message.args {
			args[i] = arg
			if cause, ok := arg.(error); ok {
				args[i] = errors.New(l.errorText(cause))
			}
		}
		return fmt.Errorf(l.format(message.key), args...).Error()
	case interface{ Unwrap() []error }:
		var details []string
		for _, cause := range message.Unwrap() {
			details = append(details, l.errorText(cause))
		}
		return strings.Join(details, "\n")
	default:
		return err.Error()
	}
}

func (m *Mod) setLanguage(language uiLanguage) {
	if m.loadingDir || !language.supported() || language == m.settings.Language.normalized() {
		return
	}
	settings := m.settings
	settings.Language = language
	status := m.node("language-status")
	if err := m.store.save(settings); err != nil {
		status.SetText(m.tr("language.saveError", err))
		status.SetHidden(false)
		return
	}
	m.settings = settings
	status.SetHidden(true)
	m.renderLanguage()
	m.renderSettings()
	m.renderAbout()
	m.renderHistory()
	m.renderTheme()
	m.renderToolApprovalMode()
	m.renderAttachments()
	m.translateGeneratedImages()
	for _, view := range m.reasoningViews {
		m.renderReasoning(view, view.text, view.thinking)
	}
	for _, view := range m.toolViews {
		m.renderToolActivity(view, view.activity)
	}
	for _, group := range m.toolGroups {
		m.renderToolGroupStatus(group)
	}
	for row, status := range m.compactionViews {
		m.renderCompactionStatus(row, status)
	}
	for _, view := range m.userMessageViews {
		m.renderMessageActions(view)
	}
	if m.messageEditor != nil {
		m.renderMessageEditor(m.messageEditor)
	}
	m.updateComposer()
}

func (m *Mod) renderLanguage() {
	language := m.settings.Language.normalized()
	m.node("document").SetAttribute("lang", string(language))
	for _, label := range staticTranslations {
		node := m.node(label.id)
		text := m.tr(label.key)
		if label.attribute == "" {
			node.SetText(text)
		} else {
			node.SetAttribute(label.attribute, text)
		}
	}
	for _, option := range languageOptions {
		id := "language-" + string(option.language)
		selected := option.language == language
		m.node(id + "-name").SetText(option.name)
		m.node(id).SetAttribute("aria-pressed", strconv.FormatBool(selected))
		m.node(id + "-check").SetHidden(!selected)
		if selected {
			current := m.node("settings-language-current")
			current.SetText(option.name)
			current.SetAttribute("lang", string(language))
		}
	}
	m.renderDrawerLabel()
}
