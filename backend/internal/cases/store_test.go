package cases

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMutationsRollbackWhenPersistenceFails(t *testing.T) {
	dataDir := t.TempDir()
	store, err := NewStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateCase("原案件", "")
	if err != nil {
		t.Fatal(err)
	}

	store.filePath = filepath.Join(dataDir, "missing", "cases.json")
	if _, err := store.UpdateCaseTitle(item.ID, "新名称"); err == nil {
		t.Fatal("expected title persistence failure")
	}
	if _, err := store.AddMessage(item.ID, "user", "未保存的消息"); err == nil {
		t.Fatal("expected message persistence failure")
	}
	if err := store.AddAssessment(Assessment{CaseID: item.ID}); err == nil {
		t.Fatal("expected assessment persistence failure")
	}
	if _, err := store.AddInvestigationResult(item.ID, "未保存的回复", Assessment{RiskLevel: stringValue("high")}); err == nil {
		t.Fatal("expected investigation result persistence failure")
	}
	if _, err := store.AddEvidence(item.ID, "chat.png", "image/png", "", "", []byte("image")); err == nil {
		t.Fatal("expected evidence persistence failure")
	}

	storedCase, err := store.GetCase(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedCase.Title != "原案件" || storedCase.RiskLevel != nil {
		t.Fatalf("case mutation was not rolled back: %#v", storedCase)
	}
	messages, err := store.Messages(item.ID)
	if err != nil || len(messages) != 0 {
		t.Fatalf("message mutation was not rolled back: %#v err=%v", messages, err)
	}
	assessments, err := store.Assessments(item.ID)
	if err != nil || len(assessments) != 0 {
		t.Fatalf("assessment mutation was not rolled back: %#v err=%v", assessments, err)
	}
	evidence, err := store.Evidence(item.ID)
	if err != nil || len(evidence) != 0 {
		t.Fatalf("evidence metadata was not rolled back: %#v err=%v", evidence, err)
	}
	files, err := os.ReadDir(store.uploadDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("orphaned evidence files remain: %#v", files)
	}
}

func stringValue(value string) *string {
	return &value
}

func TestCaseTitleFollowsFirstMessageAndPreservesRename(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	item, _ := store.CreateCaseForOwner("owner", "新的反诈调查", "")
	first := "有人让我做兼职刷单，要求先充值500元"
	if _, err := store.AddMessage(item.ID, "user", first); err != nil {
		t.Fatal(err)
	}
	_, _ = store.AddMessage(item.ID, "user", "后来又要求交解冻费")
	got, _ := store.GetCase(item.ID)
	if got.Title != first {
		t.Fatalf("first message title = %q", got.Title)
	}
	store, err = NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.ListCasesForOwner("owner")[0]; got.Title != first {
		t.Fatalf("saved title = %q", got.Title)
	}
	// Simulate an old case whose message exists but title is still a placeholder.
	legacy := store.data.Cases[item.ID]
	legacy.Title = "新的反诈调查"
	store.data.Cases[item.ID] = legacy
	got, _ = store.GetCase(item.ID)
	if got.Title != first || !got.UpdatedAt.Equal(legacy.UpdatedAt) {
		t.Fatal("legacy title or ordering changed")
	}
	_, _ = store.UpdateCaseTitle(item.ID, "新建调查")
	_, _ = store.AddMessage(item.ID, "user", "再补充一点")
	got, _ = store.GetCase(item.ID)
	if got.Title != "新建调查" {
		t.Fatal("manual title overwritten")
	}
	created, _ := store.CreateCase("", first)
	if created.Title != first {
		t.Fatal("initial message did not provide a title")
	}
	if title := messageTitle("请核实 13800138000 这个号码"); title != "请核实 [已隐去数字] 这个号码" {
		t.Fatalf("number exposed: %s", title)
	}
}
