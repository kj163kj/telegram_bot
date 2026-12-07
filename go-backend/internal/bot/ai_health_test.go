package bot

import (
	"database/sql"
	"strings"
	"testing"
)

func TestAIServingNoticeTransitions(t *testing.T) {
	primary := &aiChainModel{id: 1, name: "P", lastError: "boom"}
	backup := &aiChainModel{id: 2, name: "B", lastError: "bang"}
	pair := aiServingState{primaryID: sql.NullInt64{Int64: 1, Valid: true}, backupID: sql.NullInt64{Int64: 2, Valid: true}}
	state := func(serving string, backupDown bool) aiServingState {
		s := pair
		s.serving, s.backupDown = serving, backupDown
		s.outageSecs = sql.NullInt64{Int64: 125, Valid: serving == aiServingNone}
		return s
	}
	down := func(m *aiChainModel) *aiChainModel { c := *m; c.down = true; return &c }
	cases := []struct {
		name  string
		old   aiServingState
		chain aiChain
		want  string
	}{
		{"steady", state(aiServingPrimary, false), aiChain{primary, backup}, ""},
		{"to backup", state(aiServingPrimary, false), aiChain{down(primary), backup}, "已切换到备用模型"},
		{"to none", state(aiServingBackup, false), aiChain{down(primary), down(backup)}, "AI 不可用"},
		{"none to backup", state(aiServingNone, true), aiChain{down(primary), backup}, "不可用约 <b>2 分钟</b>"},
		{"none to primary", state(aiServingNone, true), aiChain{primary, down(backup)}, "备用模型 B 仍不可用"},
		{"back to primary", state(aiServingBackup, false), aiChain{primary, backup}, "已切回主模型"},
		{"backup recovers", state(aiServingPrimary, true), aiChain{primary, backup}, "备用模型已恢复"},
		{"switched off", state(aiServingPrimary, false), aiChain{}, ""},
		{"switched on", state(aiServingOff, false), aiChain{primary, nil}, ""},
		{"switched on while down", state(aiServingOff, false), aiChain{down(primary), nil}, "备用模型：未设置"},
	}
	for _, tc := range cases {
		got := aiServingNotice(tc.old, tc.chain, tc.chain.serving(), 3)
		if tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("%s: notice %q, want %q", tc.name, got, tc.want)
		}
	}
}
