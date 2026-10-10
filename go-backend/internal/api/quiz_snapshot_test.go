package api

import "testing"

func TestQuizRequiresAssignedCompleteSet(t *testing.T) {
	questions := []quizQuestionSnapshot{{ID: 1, Options: []string{"a", "b"}, Answer: 0}, {ID: 2, Options: []string{"a", "b"}, Answer: 1}}
	for _, answers := range []map[int64]string{{1: "0"}, {1: "0", 3: "1"}, {1: "0", 2: "2"}, {1: "0", 2: "1", 3: "0"}, {1: "0", 2: ""}} {
		if _, err := validateQuizAnswers(questions, answers); err == nil {
			t.Fatalf("accepted invalid answers: %v", answers)
		}
	}
	correct, err := validateQuizAnswers(questions, map[int64]string{1: "1", 2: "0"})
	if err != nil || correct[1] != "0" || correct[2] != "1" {
		t.Fatalf("snapshot grading failed: %v %v", correct, err)
	}
}
