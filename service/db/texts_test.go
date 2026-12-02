package db

import (
	"context"
	"testing"
	"time"
	"vocabulary_trainer/models"
)

func newTestText(t *testing.T, s *Store, userID int64) int64 {
	t.Helper()
	id, err := s.CreateText(context.Background(), userID, models.Text{
		Topic: "at the station", Format: models.TextFormatStory, Length: models.TextLengthShort,
		Focus: SentenceFocusAll, Tags: []string{"hsk1"}, Even: true, Langs: []string{"en", "de"},
	})
	if err != nil {
		t.Fatalf("CreateText: %v", err)
	}
	return id
}

func sampleSentences() []models.TextSentence {
	return []models.TextSentence{
		{Zh: "我吃米饭。", Translations: map[string]string{"en": "I eat rice."}, Segments: []models.TextSegment{
			{Text: "我", Pinyin: "wǒ", WordID: 1, Kind: models.TextSegmentWord},
			{Text: "吃", Pinyin: "chī", WordID: 2, Kind: models.TextSegmentWord},
			{Text: "米饭", Pinyin: "mǐ fàn", WordID: 3, Kind: models.TextSegmentWord},
			{Text: "。", Kind: models.TextSegmentPunct},
		}},
		{Zh: "你好！", Speaker: "A", Translations: map[string]string{"en": "Hello!"}, Segments: []models.TextSegment{
			{Text: "你好", Pinyin: "nǐ hǎo", Kind: models.TextSegmentUnknown, Glosses: map[string][]string{"en": {"hello"}}},
			{Text: "！", Kind: models.TextSegmentPunct},
		}},
	}
}

func TestCreateText_QueuesGenerateJobAndIsScopedToUser(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := newTestText(t, s, testUserID)

	got, err := s.GetText(ctx, testUserID, id)
	if err != nil || got == nil {
		t.Fatalf("GetText: %v, %v", got, err)
	}
	if got.Status != models.TextStatusGenerating || got.Topic != "at the station" || !got.Even || len(got.Langs) != 2 || got.Tags[0] != "hsk1" {
		t.Errorf("text = %+v", got)
	}
	if other, err := s.GetText(ctx, 3, id); err != nil || other != nil {
		t.Errorf("another user must not see the text: %+v, %v", other, err)
	}
	jobs, err := s.ListTextGenerateJobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].TextID != id || jobs[0].UserID != testUserID {
		t.Fatalf("generate jobs = %+v, %v", jobs, err)
	}
	if busy, _ := s.HasGeneratingText(ctx, testUserID); !busy {
		t.Error("HasGeneratingText = false, want true")
	}
	if n, _ := s.CountTextsToday(ctx, testUserID); n != 1 {
		t.Errorf("CountTextsToday = %d, want 1", n)
	}
}

func TestSaveTextResult_StoresSentencesWordsAndQueuesTTS(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := newTestText(t, s, testUserID)
	if err := s.SaveTextResult(ctx, id, "吃饭", map[string]string{"en": "Eating"}, sampleSentences(), []int64{1, 2, 3}); err != nil {
		t.Fatalf("SaveTextResult: %v", err)
	}
	got, _ := s.GetText(ctx, testUserID, id)
	if got.Status != models.TextStatusAudio || got.Title != "吃饭" || got.TitleTranslations["en"] != "Eating" {
		t.Errorf("text = %+v", got)
	}
	if got.SentenceCount != 2 || got.AudioCount != 0 || len(got.Sentences) != 2 {
		t.Fatalf("counts %d/%d, sentences %d", got.AudioCount, got.SentenceCount, len(got.Sentences))
	}
	s2 := got.Sentences[1]
	if s2.Pos != 1 || s2.Speaker != "A" || s2.Translations["en"] != "Hello!" || s2.Segments[0].Glosses["en"][0] != "hello" || s2.Audio != models.TextAudioPending {
		t.Errorf("sentence 2 = %+v", s2)
	}
	if jobs, _ := s.ListTextGenerateJobs(ctx); len(jobs) != 0 {
		t.Errorf("generate job left: %+v", jobs)
	}
	if busy, _ := s.HasGeneratingText(ctx, testUserID); busy {
		t.Error("HasGeneratingText = true after the result")
	}
	uses, err := s.textWordUses(ctx, testUserID)
	if err != nil || uses[2] != 1 {
		t.Errorf("text word uses = %v, %v", uses, err)
	}
}

func TestTextTTSJobs_DueOrderRescheduleAndFinish(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := newTestText(t, s, testUserID)
	if err := s.SaveTextResult(ctx, id, "吃饭", nil, sampleSentences(), nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	job, err := s.NextTextTTSJob(ctx, now)
	if err != nil || job == nil || job.TextID != id || job.Pos != 0 || job.Zh != "我吃米饭。" {
		t.Fatalf("NextTextTTSJob = %+v, %v", job, err)
	}
	if err := s.RescheduleTextTTSJob(ctx, job.ID, 1, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	next, _ := s.NextTextTTSJob(ctx, now)
	if next == nil || next.Pos != 1 {
		t.Fatalf("after reschedule next = %+v, want pos 1", next)
	}
	if err := s.FinishTextTTSJob(ctx, *next, true); err != nil {
		t.Fatal(err)
	}
	later, _ := s.NextTextTTSJob(ctx, now.Add(2*time.Minute))
	if later == nil || later.Pos != 0 || later.Attempts != 1 {
		t.Fatalf("rescheduled job = %+v", later)
	}
	if err := s.FinishTextTTSJob(ctx, *later, false); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetText(ctx, testUserID, id)
	if got.Status != models.TextStatusReady || got.AudioCount != 1 {
		t.Errorf("status %q audio %d, want ready 1", got.Status, got.AudioCount)
	}
	if got.Sentences[0].Audio != models.TextAudioFailed || got.Sentences[1].Audio != models.TextAudioReady {
		t.Errorf("audio = %q, %q", got.Sentences[0].Audio, got.Sentences[1].Audio)
	}
	if j, _ := s.NextTextTTSJob(ctx, now.Add(time.Hour)); j != nil {
		t.Errorf("job left: %+v", j)
	}
}

func TestFailAndRetryText(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := newTestText(t, s, testUserID)
	if ok, err := s.RetryText(ctx, testUserID, id); err != nil || ok {
		t.Errorf("retry of a generating text = %v, %v; want false", ok, err)
	}
	if err := s.FailText(ctx, id, "LLM down"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetText(ctx, testUserID, id)
	if got.Status != models.TextStatusFailed || got.Error != "LLM down" {
		t.Errorf("text = %+v", got)
	}
	if jobs, _ := s.ListTextGenerateJobs(ctx); len(jobs) != 0 {
		t.Errorf("generate job left after fail: %+v", jobs)
	}
	if ok, _ := s.RetryText(ctx, 3, id); ok {
		t.Error("another user retried the text")
	}
	if ok, err := s.RetryText(ctx, testUserID, id); err != nil || !ok {
		t.Fatalf("RetryText = %v, %v", ok, err)
	}
	got, _ = s.GetText(ctx, testUserID, id)
	if got.Status != models.TextStatusGenerating || got.Error != "" {
		t.Errorf("after retry = %+v", got)
	}
	if jobs, _ := s.ListTextGenerateJobs(ctx); len(jobs) != 1 {
		t.Errorf("retry queued %d jobs, want 1", len(jobs))
	}
}

func TestDeleteText_RemovesRowsAndJobs(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	id := newTestText(t, s, testUserID)
	if err := s.SaveTextResult(ctx, id, "吃饭", nil, sampleSentences(), []int64{1}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.DeleteText(ctx, 3, id); ok {
		t.Error("another user deleted the text")
	}
	if ok, err := s.DeleteText(ctx, testUserID, id); err != nil || !ok {
		t.Fatalf("DeleteText = %v, %v", ok, err)
	}
	if got, _ := s.GetText(ctx, testUserID, id); got != nil {
		t.Error("text still there")
	}
	if j, _ := s.NextTextTTSJob(ctx, time.Now().Add(time.Hour)); j != nil {
		t.Errorf("tts job left: %+v", j)
	}
	if uses, _ := s.textWordUses(ctx, testUserID); len(uses) != 0 {
		t.Errorf("text words left: %v", uses)
	}
}

func TestListTexts_SortFilterAndRead(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	a := newTestText(t, s, testUserID)
	b, err := s.CreateText(ctx, testUserID, models.Text{Format: models.TextFormatDialogue, Length: models.TextLengthLong, Focus: SentenceFocusHardest, Langs: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	newTestText(t, s, seedFunnelUser(t, s, "other@example.com", 1))

	list, err := s.ListTexts(ctx, testUserID, TextListOptions{})
	if err != nil || len(list) != 2 || list[0].ID != b {
		t.Fatalf("newest first = %+v, %v", list, err)
	}
	if ok, err := s.MarkTextRead(ctx, testUserID, b); err != nil || !ok {
		t.Fatalf("MarkTextRead = %v, %v", ok, err)
	}
	s.MarkTextRead(ctx, testUserID, b)
	if ok, _ := s.MarkTextRead(ctx, 3, a); ok {
		t.Error("another user marked the text read")
	}
	list, _ = s.ListTexts(ctx, testUserID, TextListOptions{Sort: TextSortLeastRead})
	if list[0].ID != a || list[1].ReadCount != 2 || list[1].LastReadAt == nil {
		t.Errorf("least recently read first = %+v", list)
	}
	list, _ = s.ListTexts(ctx, testUserID, TextListOptions{Focus: SentenceFocusHardest})
	if len(list) != 1 || list[0].ID != b {
		t.Errorf("focus filter = %+v", list)
	}
	list, _ = s.ListTexts(ctx, testUserID, TextListOptions{Tag: "hsk1"})
	if len(list) != 1 || list[0].ID != a {
		t.Errorf("tag filter = %+v", list)
	}
}

func TestGetText_DeletedWordBecomesUnknown(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	rice := seedWord(t, s, "米饭", "mǐ fàn", []string{"rice"})
	id := newTestText(t, s, testUserID)
	sents := []models.TextSentence{{Zh: "米饭。", Segments: []models.TextSegment{
		{Text: "米饭", Pinyin: "mǐ fàn", WordID: rice, Kind: models.TextSegmentWord},
		{Text: "。", Kind: models.TextSegmentPunct},
	}}}
	if err := s.SaveTextResult(ctx, id, "米饭", nil, sents, []int64{rice}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetText(ctx, testUserID, id)
	if got.Sentences[0].Segments[0].Kind != models.TextSegmentWord {
		t.Fatalf("segment = %+v, want word", got.Sentences[0].Segments[0])
	}
	if err := s.DeleteWord(ctx, testUserID, rice); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetText(ctx, testUserID, id)
	if seg := got.Sentences[0].Segments[0]; seg.Kind != models.TextSegmentUnknown || seg.WordID != 0 {
		t.Errorf("segment after delete = %+v, want unknown", seg)
	}
}

func TestTextSubtitleModes_DefaultTapAndSet(t *testing.T) {
	s := openTestDB(t)
	ctx := context.Background()
	p, tr, err := s.GetTextSubtitleModes(ctx, testUserID)
	if err != nil || p != "tap" || tr != "tap" {
		t.Fatalf("defaults = %q %q %v, want tap tap", p, tr, err)
	}
	if err := s.SetTextSubtitleModes(ctx, testUserID, "on", "off"); err != nil {
		t.Fatal(err)
	}
	if p, tr, _ = s.GetTextSubtitleModes(ctx, testUserID); p != "on" || tr != "off" {
		t.Errorf("after set = %q %q, want on off", p, tr)
	}
}
