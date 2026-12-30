package runtimeenv

import (
	"errors"
	"fmt"
	"strings"
)

// SetVersion 保存某组件界面选择的版本键（对应原版 setver.sh / uci）。
func (e *Engine) SetVersion(comp, key string) (*optionData, error) {
	c := e.catalog.Get(comp)
	if c == nil {
		return nil, errors.New("未知组件：" + comp)
	}
	if !c.Sel {
		return nil, errors.New("该组件不支持选择版本：" + comp)
	}
	opt := c.Option(key)
	if opt == nil {
		return nil, errors.New("不支持的版本：" + key)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.settings.setSelected(c, key) {
		return nil, errors.New("不支持的版本：" + key)
	}
	if err := e.saveSettingsLocked(); err != nil {
		return nil, fmt.Errorf("保存设置失败：%v", err)
	}
	return opt, nil
}

// SetMirror 保存或清除自定义下载源（空字符串 = 清除，回退 main.json / 默认源）。
func (e *Engine) SetMirror(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v != "" {
		if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
			return "", errors.New("下载源需以 http:// 或 https:// 开头")
		}
		if len(v) > 512 {
			return "", errors.New("下载源地址过长")
		}
		v = strings.TrimRight(v, "/")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if v == "" {
		e.settings.Mirror = nil
	} else {
		s := v
		e.settings.Mirror = &s
	}
	if err := e.saveSettingsLocked(); err != nil {
		return "", fmt.Errorf("保存设置失败：%v", err)
	}
	return v, nil
}
