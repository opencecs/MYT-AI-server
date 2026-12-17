package taskqueue

import "testing"

func TestPruneFinishedKeepsActiveAndNewestFinished(t *testing.T) {
	q := &Queue{
		running: make(map[string]*Task),
	}
	// 写入 215 条已完成任务 + 2 条运行中任务
	for i := 0; i < 215; i++ {
		q.tasks = append(q.tasks, &Task{
			ID:     "fin_" + itoa(i),
			Status: StatusDone,
		})
		if i == 10 || i == 100 {
			q.tasks = append(q.tasks, &Task{
				ID:     "run_" + itoa(i),
				Status: StatusRunning,
			})
		}
	}

	q.pruneFinishedLocked()

	finCount := 0
	runCount := 0
	hasOldest := false
	hasNewest := false
	for _, task := range q.tasks {
		if task.Status == StatusRunning {
			runCount++
		} else {
			finCount++
		}
		if task.ID == "fin_0" {
			hasOldest = true
		}
		if task.ID == "fin_214" {
			hasNewest = true
		}
	}
	if runCount != 2 {
		t.Fatalf("expected 2 running tasks preserved, got %d", runCount)
	}
	if finCount != maxFinishedTasks {
		t.Fatalf("expected %d finished tasks, got %d", maxFinishedTasks, finCount)
	}
	if hasOldest {
		t.Fatal("oldest finished task should be pruned")
	}
	if !hasNewest {
		t.Fatal("newest finished task should be kept")
	}
}
