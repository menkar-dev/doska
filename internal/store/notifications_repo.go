package store

// Репозиторий уведомлений: единственное место, где пишутся строки notifications. Кого уведомлять,
// решает internal/issue; наблюдателей зовут триггеры базы.

func (p effectPorts) NotifyMention(who string, task, entry int64) error {
	_, err := p.tx.Exec(`INSERT INTO notifications(who, task_id, entry_id, kind, at) VALUES (?,?,?, 'mention', ?)
		ON CONFLICT(who, entry_id) DO UPDATE SET kind = 'mention'`, who, task, entry, p.s.Stamp())
	return err
}

func (p effectPorts) NotifyWatch(who string, task, entry int64) error {
	_, err := p.tx.Exec(`INSERT INTO notifications(who, task_id, entry_id, kind, at) VALUES (?,?,?, 'watch', ?) ON CONFLICT DO NOTHING`,
		who, task, entry, p.s.Stamp())
	return err
}
