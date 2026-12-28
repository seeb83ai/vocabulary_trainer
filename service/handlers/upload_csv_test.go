package handlers_test

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"vocabulary_trainer/db"
	"vocabulary_trainer/handlers"
	"vocabulary_trainer/models"
)

func doMultipart(t *testing.T, r http.Handler, path string, fields map[string]string, fileContent string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	if fileContent != "" {
		fw, err := w.CreateFormFile("file", "words.csv")
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		if _, err := fw.Write([]byte(fileContent)); err != nil {
			t.Fatalf("write file content: %v", err)
		}
	}
	w.Close()
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// uploadRouterWithLimits builds an authenticated router whose CSV handler
// uses the given DoS limits, so the body-size and row caps can be exercised
// without constructing multi-megabyte payloads.
func uploadRouterWithLimits(s *db.Store, maxBytes int64, maxRows int) http.Handler {
	api := newTestAPI(s)
	api.UploadCSV.MaxBytes, api.UploadCSV.MaxRows = maxBytes, maxRows
	return newAPIRouter(api, handlers.WithUserID(2))
}

func TestUploadCSV_NoFile(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{"tags": "test"}, "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUploadCSV_MissingTags(t *testing.T) {
	csv := "chinese,pinyin,en\n我,wǒ,I"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{}, csv)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUploadCSV_BadCSVHeader(t *testing.T) {
	csv := "word,pinyin,en\n我,wǒ,I"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{"tags": "test"}, csv)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUploadCSV_ValidBasic(t *testing.T) {
	csv := "chinese,pinyin,en\n我要回家了,wǒ yào huí jiā le,I go home"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 1 {
		t.Errorf("want imported=1, got %d", resp["imported"])
	}
	if resp["updated"] != 0 {
		t.Errorf("want updated=0, got %d", resp["updated"])
	}
	if resp["total"] != 1 {
		t.Errorf("want total=1, got %d", resp["total"])
	}
}

func TestUploadCSV_DuplicateCallsUpdate(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "我要回家了", "wǒ yào huí jiā le", []string{"old translation"})
	csv := "chinese,pinyin,en\n我要回家了,wǒ yào huí jiā le,I go home"
	r := newRouter(s)
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 0 {
		t.Errorf("want imported=0, got %d", resp["imported"])
	}
	if resp["updated"] != 1 {
		t.Errorf("want updated=1, got %d", resp["updated"])
	}
}

// Issue #631: a CSV row for 花（动词） updates the learner's 花 (动词) and
// keeps its spelling.
func TestUploadCSV_VariantOfExistingWordUpdatesIt(t *testing.T) {
	s := openTestDB(t)
	seedWord(t, s, "花 (动词)", "huā (dòng cí)", []string{"old translation"})
	csv := "chinese,pinyin,en\n花（动词）,huā,spend"
	r := newRouter(s)
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 0 || resp["updated"] != 1 {
		t.Errorf("want imported=0 updated=1, got %v", resp)
	}
	assertOnlyWord(t, r, "花 (动词)")
}

// Two spellings of one word in the same file make one word.
func TestUploadCSV_VariantsInOneFileMakeOneWord(t *testing.T) {
	csv := "chinese,pinyin,en\n花 (动词),huā (dòng cí),spend\n花（动词）,huā,spend money"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 1 || resp["updated"] != 1 {
		t.Errorf("want imported=1 updated=1, got %v", resp)
	}
	assertOnlyWord(t, r, "花 (动词)")
}

func assertOnlyWord(t *testing.T, r http.Handler, zhText string) {
	t.Helper()
	listRec := do(t, r, "GET", "/api/words/", nil)
	var list struct {
		Total int `json:"total"`
		Words []struct {
			ZhText string `json:"zh_text"`
		} `json:"words"`
	}
	decodeJSON(t, listRec, &list)
	if list.Total != 1 || list.Words[0].ZhText != zhText {
		t.Errorf("want only %q, got %+v", zhText, list.Words)
	}
}

func TestUploadCSV_MultipleLanguages(t *testing.T) {
	csv := "chinese,pinyin,en,de\n你好,nǐ hǎo,hello,Hallo"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 1 {
		t.Errorf("want imported=1, got %d", resp["imported"])
	}
}

func TestUploadCSV_NoPinyinColumn(t *testing.T) {
	csv := "chinese,en\n我要回家了,I go home\n你好,hello"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200 for CSV without pinyin column, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 2 {
		t.Errorf("want imported=2, got %d", resp["imported"])
	}
}

func TestUploadCSV_NoPinyinMultipleLangs(t *testing.T) {
	csv := "chinese,en,de\n你好,hello,Hallo"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200 for CSV without pinyin column with multiple langs, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 1 {
		t.Errorf("want imported=1, got %d", resp["imported"])
	}
}

func TestUploadCSV_AutoGeneratesPinyinWhenColumnAbsent(t *testing.T) {
	csv := "chinese,en\n你好,hello"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var upload map[string]int
	decodeJSON(t, rec, &upload)
	if upload["imported"] != 1 {
		t.Fatalf("want imported=1, got %d", upload["imported"])
	}

	rec2 := do(t, r, "GET", "/api/words?page=1&per_page=20", nil)
	var resp models.WordListResponse
	decodeJSON(t, rec2, &resp)
	if len(resp.Words) != 1 {
		t.Fatalf("want 1 word in list, got %d", len(resp.Words))
	}
	wd := resp.Words[0]
	if wd.Pinyin == nil || *wd.Pinyin == "" {
		t.Errorf("expected pinyin to be auto-generated for %q, got nil/empty", wd.ZhText)
	}
}

func TestUploadCSV_MultipleSemicolonTranslations(t *testing.T) {
	csv := "chinese,pinyin,de\n我要回家了,wǒ yào huí jiā le,Ich gehe nach Hause; Ich gehe heim"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 1 {
		t.Errorf("want imported=1, got %d", resp["imported"])
	}
}

func TestUploadCSV_StartTraining(t *testing.T) {
	csv := "chinese,pinyin,en\n一,yī,one\n二,èr,two\n三,sān,three"
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "test", "start_training_count": "2"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["total"] != 3 {
		t.Errorf("want total=3, got %d", resp["total"])
	}
}

func TestUploadCSV_RejectsOversizedBody(t *testing.T) {
	// Tiny body cap; the multipart payload below exceeds it.
	r := uploadRouterWithLimits(openTestDB(t), 500, 5000)
	var b strings.Builder
	b.WriteString("chinese,pinyin,en\n")
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&b, "字%d,zì,meaning number %d here padding padding\n", i, i)
	}
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "t", "start_training_count": "0"}, b.String())
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413 for oversized body, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUploadCSV_RejectsTooManyRows(t *testing.T) {
	// Row cap of 2; the CSV below has 3 data rows.
	r := uploadRouterWithLimits(openTestDB(t), 0, 2)
	csv := "chinese,pinyin,en\n一,yī,one\n二,èr,two\n三,sān,three"
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "t", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for too many rows, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "too many rows") {
		t.Errorf("expected a 'too many rows' message, got %s", rec.Body.String())
	}
}

// csvSources returns zh text → lang → translation sources for the words with tag.
func csvSources(t *testing.T, r http.Handler, tag string) map[string]map[string][]string {
	t.Helper()
	rec := do(t, r, "GET", "/api/words/?per_page=50&tags="+tag, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list words: want 200, got %d: %s", rec.Code, rec.Body)
	}
	var resp struct {
		Words []struct {
			ZhText             string              `json:"zh_text"`
			TranslationSources map[string][]string `json:"translation_sources"`
		} `json:"words"`
	}
	decodeJSON(t, rec, &resp)
	out := map[string]map[string][]string{}
	for _, w := range resp.Words {
		out[w.ZhText] = w.TranslationSources
	}
	return out
}

func TestUploadCSV_DefaultSourceAppliesWithoutSourceColumn(t *testing.T) {
	r := newRouter(openTestDB(t))
	csv := "chinese,pinyin,en\n茶,chá,tea\n酒,jiǔ,liquor; wine"
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "src", "start_training_count": "0", "default_source": "cedict"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	got := csvSources(t, r, "src")
	if fmt.Sprint(got["茶"]) != "map[en:[cedict]]" || fmt.Sprint(got["酒"]) != "map[en:[cedict cedict]]" {
		t.Errorf("sources = %v, want every translation cedict", got)
	}
}

func TestUploadCSV_WithoutDefaultSourceTranslationsStayUser(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "src", "start_training_count": "0"}, "chinese,pinyin,en\n茶,chá,tea")
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := csvSources(t, r, "src"); fmt.Sprint(got["茶"]) != "map[en:[user]]" {
		t.Errorf("sources = %v, want user (today's behavior)", got)
	}
}

func TestUploadCSV_SourceColumnSetsSourcePerRow(t *testing.T) {
	r := newRouter(openTestDB(t))
	csv := "chinese,pinyin,en,source\n" +
		"汤,tāng,soup,cedict\n" +
		"饭,fàn,rice,USER\n" +
		"面,miàn,noodles,\n" +
		"肉,ròu,meat,bogus"
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "src", "start_training_count": "0", "default_source": "cedict"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 3 || resp["skipped"] != 1 {
		t.Errorf("want imported=3 skipped=1 (bogus source skips the row), got %v", resp)
	}

	got := csvSources(t, r, "src")
	want := map[string]string{"汤": "map[en:[cedict]]", "饭": "map[en:[user]]", "面": "map[en:[cedict]]"}
	for zh, w := range want {
		if fmt.Sprint(got[zh]) != w {
			t.Errorf("%s sources = %v, want %s", zh, got[zh], w)
		}
	}
	if _, ok := got["肉"]; ok {
		t.Errorf("row with an invalid source must not be imported")
	}
	if _, ok := got["汤"]["source"]; ok {
		t.Errorf("the source column must not become a language")
	}
}

func TestUploadCSV_SourceColumnMayComeBeforeLanguageColumns(t *testing.T) {
	r := newRouter(openTestDB(t))
	csv := "chinese,source,en,de\n茶,cedict,tea,Tee\n酒,user,wine,Wein"
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "src", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	got := csvSources(t, r, "src")
	if fmt.Sprint(got["茶"]) != "map[de:[cedict] en:[cedict]]" || fmt.Sprint(got["酒"]) != "map[de:[user] en:[user]]" {
		t.Errorf("sources = %v", got)
	}
}

func TestUploadCSV_RejectsUnknownDefaultSource(t *testing.T) {
	r := newRouter(openTestDB(t))
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "src", "default_source": "bogus"}, "chinese,pinyin,en\n茶,chá,tea")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUploadCSV_SourceColumnWithoutLanguageColumnIsRejected(t *testing.T) {
	r := newRouter(openTestDB(t))
	for _, csv := range []string{"chinese,source\n茶,cedict", "chinese,pinyin,source\n茶,chá,cedict"} {
		rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{"tags": "src"}, csv)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%q: want 400, got %d: %s", csv, rec.Code, rec.Body.String())
		}
	}
}

func TestUploadCSV_ExistingWordGetsSourceOfTheRow(t *testing.T) {
	s := openTestDB(t)
	seedWordFull(t, s, 2, "茶", "chá", []string{"old"}, nil, []string{"src"})
	r := newRouter(s)
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "src", "start_training_count": "0"}, "chinese,pinyin,en,source\n茶,chá,tea,cedict")
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["updated"] != 1 {
		t.Fatalf("want updated=1, got %v", resp)
	}
	if got := csvSources(t, r, "src"); fmt.Sprint(got["茶"]) != "map[en:[cedict]]" {
		t.Errorf("sources = %v, want the updated translation marked cedict", got)
	}
}

func TestUploadCSV_LibraryUserIsRejected(t *testing.T) {
	s := openTestDB(t)
	r := newRouterWithUserID(s, db.LibraryUserID)
	rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{"tags": "test"}, "chinese,pinyin,en\n我,wǒ,I")
	if rec.Code != http.StatusForbidden {
		t.Errorf("want 403, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUploadCSV_DictionaryWordGetsLibraryUpdates(t *testing.T) {
	s := openTestDB(t)
	seedCedictEntry(t, s, "墙", "en", "wall")
	r := newRouter(s)
	rec := doMultipart(t, r, "/api/words/upload-csv",
		map[string]string{"tags": "csv", "start_training_count": "0"}, "chinese,pinyin,en\n墙,qiáng,wall")
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	seedCedictEntry(t, s, "墙", "en", "partition")
	if _, err := s.RefreshLibrary(context.Background()); err != nil {
		t.Fatal(err)
	}
	listRec := do(t, r, "GET", "/api/words/?tags=csv", nil)
	var list struct {
		Words []struct {
			Translations map[string][]string `json:"translations"`
		} `json:"words"`
	}
	decodeJSON(t, listRec, &list)
	if len(list.Words) != 1 || fmt.Sprint(list.Words[0].Translations["en"]) != "[partition wall]" {
		t.Errorf("words = %+v, want 墙 with the dictionary update", list.Words)
	}
}

func TestUploadCSV_TraditionalWordBecomesSimplified(t *testing.T) {
	s := openTestDB(t)
	if _, err := s.ExecForTest(`INSERT INTO cedict_entries (simplified, traditional, lang, pinyin, definition) VALUES ('门', '門', 'en', 'mén', 'door')`); err != nil {
		t.Fatal(err)
	}
	existing := seedWord(t, s, "门", "mén", []string{"door"})
	r := newRouter(s)
	csv := "chinese,pinyin,en\n門窗,mén chuāng,doors and windows\n門,mén,gate\n"
	rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{"tags": "test", "start_training_count": "0"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 1 || resp["updated"] != 1 {
		t.Errorf("imported %d updated %d, want 门窗 new and 门 updated", resp["imported"], resp["updated"])
	}
	id, err := s.GetWordIDByZhText(context.Background(), 2, "门窗")
	if err != nil || id == 0 {
		t.Fatalf("门窗 not stored as simplified: id %d err %v", id, err)
	}
	wd, err := s.GetWordByID(context.Background(), 2, id)
	if err != nil || wd.Traditional != "門窗" {
		t.Errorf("traditional of 门窗 = %q (%v), want 門窗", wd.Traditional, err)
	}
	if wd, _ := s.GetWordByID(context.Background(), 2, existing); wd.Traditional != "門" {
		t.Errorf("traditional of 门 = %q, want 門", wd.Traditional)
	}
}

// The file of Vocabulary → Download starts with a BOM and can have columns
// that the upload does not use.
func TestUploadCSV_ReadsTheDownloadedFile(t *testing.T) {
	s := openTestDB(t)
	r := newRouter(s)
	csv := "\uFEFFChinese,Pinyin,en,de,Tags,Level,Accuracy,Attempts,Due Date\n" +
		"女人要吃饺子。,nǚrén yào chī jiǎozi.,The woman wants to eat dumplings.; a\\; b,Die Frau will Dumplings essen.,food; again; to eat,Learning,50%,2,2026-12-28\n"
	rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{"tags": "again"}, csv)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]int
	decodeJSON(t, rec, &resp)
	if resp["imported"] != 1 || resp["skipped"] != 0 {
		t.Fatalf("resp = %v, want 1 imported and 0 skipped", resp)
	}
	w := wordByText(t, s, "女人要吃饺子。")
	want := map[string][]string{"en": {"The woman wants to eat dumplings.", "a; b"}, "de": {"Die Frau will Dumplings essen."}}
	if !reflect.DeepEqual(w.Translations, want) {
		t.Errorf("translations = %v, want %v", w.Translations, want)
	}
	if want := []string{"again", "food", "to eat"}; !reflect.DeepEqual(sortedCopy(w.Tags), want) {
		t.Errorf("tags = %v, want %v", w.Tags, want)
	}
}

// A column that is no language is an error for the whole file. Before, the
// upload skipped each row without a reason.
func TestUploadCSV_RejectsUnknownColumn(t *testing.T) {
	r := newRouter(openTestDB(t))
	for header, want := range map[string]string{
		"Chinese,Pinyin,Translations": "download the vocabulary again",
		"chinese,pinyin,en,fr":        `unknown CSV column "fr"`,
	} {
		rec := doMultipart(t, r, "/api/words/upload-csv", map[string]string{"tags": "test"}, header+"\n女,nǚ,Frau; woman\n")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), strings.ReplaceAll(want, `"`, `\"`)) {
			t.Errorf("%s: got %d %s, want 400 with %s", header, rec.Code, rec.Body.String(), want)
		}
	}
}
