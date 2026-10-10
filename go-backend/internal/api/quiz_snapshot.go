package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

type quizQuestionSnapshot struct {
	ID      int64    `json:"id"`
	Content string   `json:"content"`
	Options []string `json:"options"`
	Answer  int      `json:"answer"`
}

func (s *Server) loadQuizSnapshot(ctx context.Context, token *quizToken) ([]quizQuestionSnapshot, int, error) {
	var raw []byte
	var required *int
	if err := s.store.DB().QueryRowContext(ctx, "SELECT question_snapshot,required_correct_snapshot FROM quiz_tokens WHERE token=?", token.Token).Scan(&raw, &required); err != nil {
		return nil, 0, err
	}
	if len(raw) == 0 {
		return nil, 0, nil
	}
	var questions []quizQuestionSnapshot
	if err := json.Unmarshal(raw, &questions); err != nil {
		return nil, 0, err
	}
	if required == nil || *required < 1 || *required > len(questions) {
		return nil, 0, fmt.Errorf("invalid quiz threshold snapshot")
	}
	return questions, *required, nil
}

func (s *Server) createQuizSnapshot(ctx context.Context, token *quizToken) ([]quizQuestionSnapshot, int, error) {
	questions, required, err := s.loadQuizSnapshot(ctx, token)
	if err != nil || len(questions) > 0 {
		return questions, required, err
	}
	countText, err := s.store.GroupSetting(ctx, token.ChatID, "quiz_count", "10")
	if err != nil {
		return nil, 0, err
	}
	count, _ := strconv.Atoi(countText)
	count = maxInt(1, minInt(count, 100))
	query := "SELECT id,content,option_a,option_b,option_c,option_d,options_json,answer_index FROM questions WHERE active=1 AND chat_id=? ORDER BY RAND() LIMIT ?"
	items, err := s.store.QueryMaps(ctx, query, token.ChatID, count)
	if err != nil {
		return nil, 0, err
	}
	if len(items) == 0 && token.ChatID != 0 {
		items, err = s.store.QueryMaps(ctx, query, int64(0), count)
	}
	if err != nil {
		return nil, 0, err
	}
	if len(items) == 0 {
		return nil, 0, fmt.Errorf("question bank is empty")
	}
	for _, item := range items {
		q := quizQuestionSnapshot{ID: telegramInt(item["id"]), Content: stringValue(item["content"]), Options: questionOptions(item), Answer: int(telegramInt(item["answer_index"]))}
		if len(q.Options) < 2 || q.Answer < 0 || q.Answer >= len(q.Options) {
			return nil, 0, fmt.Errorf("invalid question %d", q.ID)
		}
		questions = append(questions, q)
	}
	requiredText, err := s.store.GroupSetting(ctx, token.ChatID, "required_correct_count", "")
	if err != nil {
		return nil, 0, err
	}
	required, _ = strconv.Atoi(requiredText)
	if required < 1 {
		rateText, err := s.store.GroupSetting(ctx, token.ChatID, "pass_rate", "0.9")
		if err != nil {
			return nil, 0, err
		}
		rate, err := strconv.ParseFloat(rateText, 64)
		if err != nil || math.IsNaN(rate) || rate <= 0 || rate > 1 {
			return nil, 0, fmt.Errorf("invalid quiz pass rate")
		}
		required = maxInt(1, int(math.Ceil(float64(len(questions))*rate)))
	}
	required = minInt(required, len(questions))
	raw, err := json.Marshal(questions)
	if err != nil {
		return nil, 0, err
	}
	_, err = s.store.DB().Exec(ctx, "UPDATE quiz_tokens SET question_snapshot=?,required_correct_snapshot=? WHERE token=? AND used=0", string(raw), required, token.Token)
	return questions, required, err
}

func validateQuizAnswers(questions []quizQuestionSnapshot, submitted map[int64]string) (map[int64]string, error) {
	if len(questions) == 0 || len(submitted) != len(questions) {
		return nil, fmt.Errorf("submit the complete assigned question set")
	}
	correct := make(map[int64]string, len(questions))
	for _, q := range questions {
		answer, ok := submitted[q.ID]
		index, err := strconv.Atoi(answer)
		if !ok || err != nil || index < 0 || index >= len(q.Options) {
			return nil, fmt.Errorf("invalid or missing answer for question %d", q.ID)
		}
		correct[q.ID] = strconv.Itoa(q.Answer)
	}
	return correct, nil
}
