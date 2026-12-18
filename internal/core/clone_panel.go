package core

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"qunguan/internal/tg"
)

// 每一页只展示一类配置，或同一个群的若干项变更。
const clonePageSize = 7

type clonePage struct {
	group  string
	target int64
	first  int
}

func (v CloneView) pages() []clonePage {
	var pages []clonePage
	switch v.Stage {
	case "fields":
		for _, field := range v.Fields {
			if len(pages) == 0 || pages[len(pages)-1].group != field.Group {
				pages = append(pages, clonePage{group: field.Group})
			}
		}
	case "preview":
		for _, t := range v.Targets {
			if !t.Selected {
				continue
			}
			for first := 0; first < max(1, len(t.Changes)); first += clonePageSize {
				pages = append(pages, clonePage{target: t.ID, first: first})
			}
		}
	default:
		count := 0
		for _, t := range v.Targets {
			if v.Stage == "targets" && !t.matches(v.Search) || v.Stage == "result" && !t.Selected {
				continue
			}
			if count%clonePageSize == 0 {
				pages = append(pages, clonePage{first: count})
			}
			count++
		}
	}
	if len(pages) == 0 {
		return []clonePage{{}}
	}
	return pages
}

func (v CloneView) targetByID(id int64) *cloneTarget {
	for i := range v.Targets {
		if v.Targets[i].ID == id {
			return &v.Targets[i]
		}
	}
	return nil
}

func (s *Service) searchCloneGroups(ctx context.Context, actor int64, query string) error {
	panel, ok := s.store.Panel(actor)
	if !ok || panel.PrivateChatID != actor || panel.SelectedChat >= 0 || panel.MessageID <= 0 {
		return bad("请先打开克隆配置，进入目标群列表。")
	}
	source := panel.SelectedChat
	view, err := s.CloneSettings(ctx, actor, source, CloneCommand{Action: "open"})
	if err != nil {
		return err
	}
	if view.Stage != "targets" {
		return bad("请先打开克隆配置，进入目标群列表。")
	}
	view, err = s.CloneSettings(ctx, actor, source, CloneCommand{Action: "search", Revision: view.Revision, Key: query})
	if err != nil {
		return err
	}
	s.presentClone(ctx, actor, source, panel.MessageID, view, 0)
	return nil
}

func (s *Service) cloneCallback(ctx context.Context, q *tg.CallbackQuery, data string) error {
	parts := strings.Split(data, ":")
	if len(parts) != 2 && len(parts) != 5 {
		return bad("请重新打开克隆配置")
	}
	source, err := parseChatID(parts[0])
	if err != nil {
		return bad("来源群无效")
	}
	actor, mid := q.From.ID, q.Message.MessageID
	if err := s.policyTarget(q, q.Message.Chat.ID, mid, source); err != nil {
		return err
	}
	view, err := s.CloneSettings(ctx, actor, source, CloneCommand{Action: "open"})
	if err != nil {
		return err
	}
	if len(parts) == 2 && parts[1] == "open" {
		s.presentClone(ctx, actor, source, mid, view, 0)
		return nil
	}
	if len(parts) != 5 || view.Revision != parts[1] {
		s.presentClone(ctx, actor, source, mid, view, 0)
		return bad("另一端已更新，已刷新当前进度，请核对后再操作。")
	}
	page, err := strconv.Atoi(parts[3])
	pages := view.pages()
	if err != nil || page < 0 || page >= len(pages) {
		return bad("页码无效")
	}
	if parts[2] == "page" {
		s.presentClone(ctx, actor, source, mid, view, page)
		return nil
	}
	cmd := CloneCommand{Action: parts[2], Revision: view.Revision, Key: parts[4]}
	switch cmd.Action {
	case "section":
		cmd.Key = pages[page].group
	case "target":
		index, err := strconv.Atoi(cmd.Key)
		if err != nil || index < 0 || index >= len(view.Targets) {
			return bad("目标群无效")
		}
		cmd.Target = view.Targets[index].ID
	case "change":
		cmd.Target = pages[page].target
	case "targets", "back", "reset", "preview", "apply", "search":
		page = 0
	}
	view, err = s.CloneSettings(ctx, actor, source, cmd)
	if err != nil {
		return err
	}
	s.presentClone(ctx, actor, source, mid, view, page)
	return nil
}

func (s *Service) presentClone(ctx context.Context, actor, source int64, mid int, v CloneView, page int) {
	pages := v.pages()
	page = min(page, len(pages)-1)
	current := pages[page]
	prefix := "cl:" + itoa(source) + ":" + v.Revision + ":"
	button := func(label, action, key string) tg.InlineButton {
		return btn(label, prefix+action+":"+strconv.Itoa(page)+":"+key)
	}
	var body strings.Builder
	fmt.Fprintf(&body, "<b>📋 克隆配置</b> · %s\n来源群 %s（%d）\n", map[string]string{"fields": "选配置", "targets": "选目标群", "preview": "预览差异", "result": "应用结果"}[v.Stage], esc(clip(v.Title, 50)), source)
	var rows [][]tg.InlineButton
	var primary []tg.InlineButton
	switch v.Stage {
	case "fields":
		fmt.Fprintf(&body, "\n<b>%s</b> · 共选 %d 项，使用已保存的设置。\n", current.group, v.fieldCount())
		var items []tg.InlineButton
		list := false
		for _, f := range v.Fields {
			if f.Group != current.group {
				continue
			}
			fmt.Fprintf(&body, "\n%s · %s", f.Label, esc(clip(f.Value, 40)))
			items = append(items, button(mark(f.Selected, f.Label), "field", f.Key))
			list = list || f.List
		}
		rows = append(rows, two(items...).InlineKeyboard...)
		if list {
			rows = append(rows, row(button(mark(!v.Replace, "合并去重"), "list-mode", "merge"), button(mark(v.Replace, "覆盖列表"), "list-mode", "replace")))
		}
		rows = append(rows, row(button("本类全选/取消", "section", ""), button("常用项", "common", ""), button("清空", "clear", "")))
		if v.fieldCount() > 0 {
			primary = row(button("选择目标群 →", "targets", ""))
		}
	case "targets":
		fmt.Fprintf(&body, "\n已选 %d 个群。发送 <code>/findgroup 群名或ID</code> 搜索。", v.targetCount())
		if v.Search != "" {
			fmt.Fprintf(&body, "\n搜索 %s", esc(v.Search))
			rows = append(rows, row(button("清除搜索", "search", "")))
		}
		n := 0
		for i, t := range v.Targets {
			if !t.matches(v.Search) {
				continue
			}
			n++
			if n <= current.first || n > current.first+clonePageSize {
				continue
			}
			label := clip(t.Title, 23) + " · " + itoa(t.ID)
			if !t.Allowed {
				fmt.Fprintf(&body, "\n%s · 仅可查看", esc(label))
				continue
			}
			rows = append(rows, row(button(mark(t.Selected, label), "target", strconv.Itoa(i))))
		}
		if n == 0 {
			body.WriteString("\n暂无匹配的其他群组。")
		} else {
			rows = append(rows, row(button("全选/取消匹配群", "all", "")))
		}
		primary = row(button("上一步", "back", ""))
		if v.targetCount() > 0 {
			primary = append(primary, button("预览差异 →", "preview", ""))
		}
	case "preview":
		t := v.targetByID(current.target)
		if t == nil {
			return
		}
		fmt.Fprintf(&body, "\n<b>%s</b>（%d）\n", esc(clip(t.Title, 50)), t.ID)
		if t.Reason != "" {
			body.WriteString(esc(t.Reason))
		}
		if v.Replace {
			body.WriteString("选择的词表和审核规则将覆盖目标列表。\n")
		}
		for _, c := range t.Changes[current.first:min(current.first+clonePageSize, len(t.Changes))] {
			if c.Reason != "" {
				fmt.Fprintf(&body, "\n%s · %s", c.Label, esc(clip(c.Reason, 62)))
				continue
			}
			fmt.Fprintf(&body, "\n%s · %s → %s", c.Label, esc(clip(c.Before, 60)), esc(clip(c.After, 60)))
			rows = append(rows, row(button(mark(c.Selected, c.Label), "change", c.Key)))
		}
		groups, fields := 0, 0
		for _, g := range v.Targets {
			if g.Selected && len(g.keys()) > 0 {
				groups++
				fields += len(g.keys())
			}
		}
		fmt.Fprintf(&body, "\n\n取消勾选只影响本群。共 %d 群、%d 项待应用。", groups, fields)
		primary = row(button("上一步", "back", ""))
		if groups > 0 {
			primary = append(primary, button(fmt.Sprintf("应用到 %d 群", groups), "apply", ""))
		}
	case "result":
		n := 0
		for _, t := range v.Targets {
			if !t.Selected {
				continue
			}
			n++
			if n <= current.first || n > current.first+clonePageSize {
				continue
			}
			fmt.Fprintf(&body, "\n<b>%s</b>（%d）", esc(clip(t.Title, 35)), t.ID)
			if t.Reason != "" {
				fmt.Fprintf(&body, " · 跳过，%s\n", esc(clip(t.Reason, 70)))
				continue
			}
			fmt.Fprintf(&body, " · 已应用 %d 项\n", t.Applied)
			var skipped []string
			for _, c := range t.Changes {
				if !c.Selected {
					reason := c.Reason
					if reason == "" {
						reason = "已取消"
					}
					skipped = append(skipped, c.Label+"（"+reason+"）")
				}
			}
			if len(skipped) > 0 {
				body.WriteString(esc(clip(strings.Join(skipped, "、"), 170)) + "\n")
			}
		}
		primary = row(button("重新克隆", "reset", ""))
	}
	if len(pages) > 1 {
		var nav []tg.InlineButton
		if page > 0 {
			nav = append(nav, btn("‹ 上页", prefix+"page:"+strconv.Itoa(page-1)+":"))
		}
		nav = append(nav, rowLabel(itoa(source), fmt.Sprintf("%d / %d", page+1, len(pages))))
		if page+1 < len(pages) {
			nav = append(nav, btn("下页 ›", prefix+"page:"+strconv.Itoa(page+1)+":"))
		}
		rows = append(rows, nav)
	}
	if len(primary) > 0 {
		rows = append(rows, primary)
	}
	if address := s.MiniAppURL(); address != "" {
		rows = append(rows, row(tg.InlineButton{Text: "📱 在小程序继续", WebApp: &tg.WebAppInfo{URL: address + "?chat=" + itoa(source) + "&tool=clone"}}))
	}
	rows = append(rows, row(btn("🔄 同步进度", "cl:"+itoa(source)+":open"), btn("🔙 返回群设置", "home:"+itoa(source))))
	s.present(ctx, actor, actor, mid, body.String(), keyboard(rows...), source)
}
