package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/agentarts"
	"shieldagent/backend/internal/cases"
	"shieldagent/backend/internal/groq"
)

type evidenceAnalyzerStub struct {
	imageCalls int
	textInput  string
	imageErr   error
}

func (*evidenceAnalyzerStub) Configured() bool { return true }
func (s *evidenceAnalyzerStub) AnalyzeImage(_ context.Context, _ string, _ []byte) (string, error) {
	s.imageCalls++
	if s.imageErr != nil {
		return "", s.imageErr
	}
	return "图片中显示可疑转账。", nil
}
func (s *evidenceAnalyzerStub) AnalyzeText(_ context.Context, text string) (string, error) {
	s.textInput = text
	return "文档提到充值500元。", nil
}
func (*evidenceAnalyzerStub) Transcribe(context.Context, string, string, []byte) (string, error) {
	return "", nil
}

func TestUploadImagePersistsGroqAnalysis(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateCaseForOwner(testOwnerID(), "材料解析测试", "")
	if err != nil {
		t.Fatal(err)
	}
	analyzer := &evidenceAnalyzerStub{}
	server := NewServerWithStoreAndTranscriber(agentarts.NewClient("", "", time.Second), "", store, analyzer)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="file"; filename="chat.png"`)
	header.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("image bytes"))
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/cases/"+item.ID+"/evidence", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	record := httptest.NewRecorder()
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)
	if record.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", record.Code, record.Body.String())
	}
	var response struct {
		Evidence cases.Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(record.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Evidence.ParseStatus != "parsed" || !strings.Contains(response.Evidence.ParsedText, "可疑转账") || analyzer.imageCalls != 1 {
		t.Fatalf("analysis not saved: %#v", response.Evidence)
	}
	stored, err := store.Evidence(item.ID)
	if err != nil || len(stored) != 1 || stored[0].ParseStatus != "parsed" {
		t.Fatalf("analysis not persisted: %#v %v", stored, err)
	}
}

func TestExtractDOCXText(t *testing.T) {
	var content bytes.Buffer
	writer := zip.NewWriter(&content)
	file, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte("<w:document xmlns:w='urn:test'><w:body><w:p><w:r><w:t>充值500元</w:t></w:r></w:p><w:p><w:r><w:t>要求下载应用</w:t></w:r></w:p></w:body></w:document>"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	text, err := extractDOCXText(content.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "充值500元") || !strings.Contains(text, "要求下载应用") {
		t.Fatalf("unexpected extracted text: %q", text)
	}
}

func TestExtractImageTextWithLocalOCR(t *testing.T) {
	ocrDir := t.TempDir()
	program := "#!/bin/sh\nif [ \"$1\" != stdin ] || [ \"$2\" != stdout ] || [ \"$3\" != -l ] || [ \"$4\" != chi_sim+eng ]; then exit 2; fi\nprintf '演示截图文字'\n"
	if err := os.WriteFile(filepath.Join(ocrDir, "tesseract"), []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", ocrDir)
	text, err := extractImageText(context.Background(), []byte("test image bytes"))
	if err != nil || text != "演示截图文字" {
		t.Fatalf("local OCR output: %q, %v", text, err)
	}
}

func TestUploadImageUsesLocalOCRAndPersistsText(t *testing.T) {
	ocrDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ocrDir, "tesseract"), []byte("#!/bin/sh\nprintf '截图中提到资料费500元'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", ocrDir)
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateCaseForOwner(testOwnerID(), "本地截图识字", "")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store)
	response := uploadEvidence(t, testIdentityHandler(server.Handler()), item.ID, "chat.png", "image/png", []byte("fake image bytes"))
	if response.Code != http.StatusCreated {
		t.Fatalf("upload returned %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Evidence cases.Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Evidence.ParseStatus != "parsed" || body.Evidence.ParsedText != "截图中提到资料费500元" {
		t.Fatalf("OCR text not persisted: %#v", body.Evidence)
	}
}

func TestUploadImageKeepsOriginalWhenLocalOCRUnavailable(t *testing.T) {
	t.Setenv("SHIELDAGENT_OCR_BIN", "")
	t.Setenv("PATH", t.TempDir())
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateCaseForOwner(testOwnerID(), "截图待解析", "")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store)
	original := []byte("original image bytes")
	response := uploadEvidence(t, testIdentityHandler(server.Handler()), item.ID, "chat.png", "image/png", original)
	if response.Code != http.StatusCreated {
		t.Fatalf("upload returned %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Evidence cases.Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	content, _, err := store.EvidenceFile(item.ID, body.Evidence.ID)
	if err != nil || !bytes.Equal(content, original) || body.Evidence.ParseStatus != "failed" || body.Evidence.ParseError == "" {
		t.Fatalf("original file was not preserved on OCR failure: %#v, %v", body.Evidence, err)
	}
}

func TestUploadDOCXWithoutExternalAnalyzerKeepsExtractedText(t *testing.T) {
	var document bytes.Buffer
	zipWriter := zip.NewWriter(&document)
	part, err := zipWriter.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("<w:document xmlns:w='urn:test'><w:body><w:p><w:r><w:t>演示证据：要求充值500元</w:t></w:r></w:p></w:body></w:document>"))
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateCaseForOwner(testOwnerID(), "本地解析测试", "")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServerWithStore(agentarts.NewClient("", "", time.Second), "", store)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="file"; filename="demo.docx"`)
	header.Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	upload, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = upload.Write(document.Bytes())
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/cases/"+item.ID+"/evidence", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	record := httptest.NewRecorder()
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)
	if record.Code != http.StatusCreated {
		t.Fatalf("upload returned %d: %s", record.Code, record.Body.String())
	}
	var response struct {
		Evidence cases.Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(record.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Evidence.ParseStatus != "parsed" || !strings.Contains(response.Evidence.ParsedText, "充值500元") {
		t.Fatalf("expected local text extraction, got status=%q text=%q", response.Evidence.ParseStatus, response.Evidence.ParsedText)
	}
}

func TestUploadDOCXExtractsAndAnalyzesText(t *testing.T) {
	var document bytes.Buffer
	zipWriter := zip.NewWriter(&document)
	part, err := zipWriter.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("<w:document xmlns:w='urn:test'><w:body><w:p><w:r><w:t>对方要求充值500元</w:t></w:r></w:p></w:body></w:document>"))
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateCaseForOwner(testOwnerID(), "DOCX解析测试", "")
	if err != nil {
		t.Fatal(err)
	}
	analyzer := &evidenceAnalyzerStub{}
	server := NewServerWithStoreAndTranscriber(agentarts.NewClient("", "", time.Second), "", store, analyzer)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	filePart, err := writer.CreateFormFile("file", "chat.docx")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = filePart.Write(document.Bytes())
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/cases/"+item.ID+"/evidence", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	record := httptest.NewRecorder()
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)
	if record.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", record.Code, record.Body.String())
	}
	if !strings.Contains(analyzer.textInput, "对方要求充值500元") {
		t.Fatalf("Groq did not receive extracted text: %q", analyzer.textInput)
	}
	var response map[string]any
	if err := json.Unmarshal(record.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	evidence := response["evidence"].(map[string]any)
	if evidence["parse_status"] != "parsed" || evidence["parsed_text"] != "文档提到充值500元。" {
		t.Fatalf("unexpected parse response: %#v", evidence)
	}
}

func TestUploadImageExplainsUnavailableVisionModel(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateCaseForOwner(testOwnerID(), "模型错误提示", "")
	if err != nil {
		t.Fatal(err)
	}
	analyzer := &evidenceAnalyzerStub{imageErr: &groq.APIError{StatusCode: http.StatusNotFound, Code: "model_not_found"}}
	server := NewServerWithStoreAndTranscriber(agentarts.NewClient("", "", time.Second), "", store, analyzer)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", "form-data; name="+strconv.Quote("file")+"; filename="+strconv.Quote("chat.png"))
	header.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("image bytes"))
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/cases/"+item.ID+"/evidence", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	record := httptest.NewRecorder()
	testIdentityHandler(server.Handler()).ServeHTTP(record, request)
	var response map[string]any
	if err := json.Unmarshal(record.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	evidence := response["evidence"].(map[string]any)
	if evidence["parse_status"] != "failed" || !strings.Contains(evidence["parse_error"].(string), "视觉模型") {
		t.Fatalf("expected model guidance, got %#v", evidence)
	}
}
