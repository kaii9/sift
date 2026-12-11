package queue

import "log"

// checkpointCompletionLocked records a finalized output before provider cleanup,
// which can outlive a normal quit. Replaying the record never downloads it again.
func (m *Manager) checkpointCompletionLocked(task *Task) {
	if m.archive == nil {
		return
	}
	completion := m.viewLocked(task)
	completion.Status = StatusCompleted
	completion.Downloaded = task.Size
	m.pendingArchives[task.ID] = completion
	if err := m.flushLocked(); err != nil {
		log.Printf("保存下载归档待办失败：%v", err)
	}
}

func (m *Manager) retryArchivesLocked() {
	if m.archive == nil {
		return
	}
	for id, output := range m.pendingArchives {
		if m.jobs[id] != nil {
			continue
		}
		if err := m.archive(output); err != nil {
			log.Printf("写入下载历史失败，稍后重试：%v", err)
			continue
		}
		delete(m.pendingArchives, id)
		m.saveLocked()
	}
}
