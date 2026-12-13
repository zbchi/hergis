package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const maxExtractedText = 2 << 20

var ErrPDFNoText = errors.New("PDF has no extractable text")
var ErrImageNoText = errors.New("图片中未识别到文字")

func extractImageText(ctx context.Context, content []byte) (string, error) {
	binaryName := strings.TrimSpace(os.Getenv("SHIELDAGENT_OCR_BIN"))
	if binaryName == "" {
		binaryName = "tesseract"
	}
	binary, err := exec.LookPath(binaryName)
	if err != nil {
		return "", errors.New("本机未安装 Tesseract OCR；图片已保存但暂无法识别文字")
	}
	ocrCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"stdin", "stdout", "-l", "chi_sim+eng", "--psm", "6"}
	if tessdataDir := strings.TrimSpace(os.Getenv("SHIELDAGENT_OCR_TESSDATA_DIR")); tessdataDir != "" {
		args = append(args, "--tessdata-dir", tessdataDir)
	}
	cmd := exec.CommandContext(ocrCtx, binary, args...)
	cmd.Stdin = bytes.NewReader(content)
	cmd.Stderr = io.Discard
	if libDir := strings.TrimSpace(os.Getenv("SHIELDAGENT_OCR_LIB_DIR")); libDir != "" {
		path := libDir
		if existing := os.Getenv("LD_LIBRARY_PATH"); existing != "" {
			path += string(os.PathListSeparator) + existing
		}
		cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+path)
	}
	output, err := cmd.Output()
	if err != nil {
		if errors.Is(ocrCtx.Err(), context.DeadlineExceeded) {
			return "", errors.New("图片识别超时")
		}
		return "", errors.New("图片识别失败；请检查图片格式和简体中文 OCR 语言包")
	}
	if len(output) > maxExtractedText {
		output = output[:maxExtractedText]
	}
	text := strings.TrimSpace(string(output))
	if text == "" {
		return "", ErrImageNoText
	}
	return text, nil
}

func extractEvidenceText(ctx context.Context, filename string, content []byte) (string, error) {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".pdf":
		return extractPDFText(ctx, content)
	case ".docx":
		return extractDOCXText(content)
	case ".doc":
		return extractLegacyDOCText(ctx, content)
	default:
		return "", fmt.Errorf("不支持解析此文件类型")
	}
}

func extractPDFText(ctx context.Context, content []byte) (string, error) {
	binary, err := exec.LookPath("pdftotext")
	if err != nil {
		return "", errors.New("服务器未安装 pdftotext，无法解析 PDF")
	}
	tempDir, err := os.MkdirTemp("", "shieldagent-pdf-*")
	if err != nil {
		return "", errors.New("准备 PDF 解析失败")
	}
	defer os.RemoveAll(tempDir)
	input := filepath.Join(tempDir, "evidence.pdf")
	if err := os.WriteFile(input, content, 0o600); err != nil {
		return "", errors.New("读取 PDF 失败")
	}
	parseCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(parseCtx, binary, "-layout", input, "-")
	cmd.Stderr = io.Discard
	output, err := cmd.Output()
	if err != nil {
		if errors.Is(parseCtx.Err(), context.DeadlineExceeded) {
			return "", errors.New("PDF 解析超时")
		}
		return "", errors.New("PDF 无法读取，可能是加密文件或扫描图片 PDF")
	}
	if len(output) > maxExtractedText {
		output = output[:maxExtractedText]
	}
	text := strings.TrimSpace(string(output))
	if text == "" {
		return "", ErrPDFNoText
	}
	return text, nil
}

func extractDOCXText(content []byte) (string, error) {
	reader, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return "", errors.New("DOCX 文件损坏或格式无效")
	}
	for _, file := range reader.File {
		if file.Name != "word/document.xml" {
			continue
		}
		if file.UncompressedSize64 > 10<<20 {
			return "", errors.New("DOCX 文档内容超过解析限制")
		}
		opened, err := file.Open()
		if err != nil {
			return "", errors.New("无法读取 DOCX 文档")
		}
		decoder := xml.NewDecoder(io.LimitReader(opened, 10<<20))
		var output strings.Builder
		for {
			token, err := decoder.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				_ = opened.Close()
				return "", errors.New("DOCX 文档内容格式无效")
			}
			switch value := token.(type) {
			case xml.StartElement:
				if value.Name.Local == "p" && output.Len() > 0 {
					output.WriteByte('\n')
				}
			case xml.CharData:
				output.Write([]byte(value))
			}
			if output.Len() > maxExtractedText {
				break
			}
		}
		_ = opened.Close()
		text := strings.TrimSpace(output.String())
		if text == "" {
			return "", errors.New("DOCX 文档没有可提取文字")
		}
		if len(text) > maxExtractedText {
			text = text[:maxExtractedText]
		}
		return text, nil
	}
	return "", errors.New("DOCX 中缺少正文内容")
}

func renderPDFPages(ctx context.Context, content []byte) ([][]byte, error) {
	binary, err := exec.LookPath("pdftoppm")
	if err != nil {
		return nil, errors.New("服务器未安装 pdftoppm，无法对扫描版 PDF 做 OCR")
	}
	tempDir, err := os.MkdirTemp("", "shieldagent-pdf-ocr-*")
	if err != nil {
		return nil, errors.New("准备 PDF OCR 失败")
	}
	defer os.RemoveAll(tempDir)
	input := filepath.Join(tempDir, "evidence.pdf")
	if err := os.WriteFile(input, content, 0o600); err != nil {
		return nil, errors.New("读取 PDF 失败")
	}
	outputPrefix := filepath.Join(tempDir, "page")
	parseCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(parseCtx, binary, "-f", "1", "-l", "3", "-scale-to", "1500", "-png", input, outputPrefix)
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if errors.Is(parseCtx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("PDF 页面转图超时")
		}
		return nil, errors.New("扫描版 PDF 页面无法转换")
	}
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		return nil, errors.New("读取 PDF 页面失败")
	}
	var pages [][]byte
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "page-") || filepath.Ext(entry.Name()) != ".png" {
			continue
		}
		page, err := os.ReadFile(filepath.Join(tempDir, entry.Name()))
		if err != nil {
			return nil, errors.New("读取 PDF 页面失败")
		}
		if len(page) > 5<<20 {
			return nil, errors.New("PDF 页面图像超过 5 MB，请压缩后重试")
		}
		pages = append(pages, page)
	}
	if len(pages) == 0 {
		return nil, errors.New("PDF 没有可识别的页面")
	}
	return pages, nil
}

func extractLegacyDOCText(ctx context.Context, content []byte) (string, error) {
	binary, err := exec.LookPath("antiword")
	if err != nil {
		return "", errors.New("旧版 .doc 需要服务器安装 antiword；也可另存为 .docx 或 PDF 后上传")
	}
	tempDir, err := os.MkdirTemp("", "shieldagent-doc-*")
	if err != nil {
		return "", errors.New("准备 Word 文档解析失败")
	}
	defer os.RemoveAll(tempDir)
	input := filepath.Join(tempDir, "evidence.doc")
	if err := os.WriteFile(input, content, 0o600); err != nil {
		return "", errors.New("读取 Word 文档失败")
	}
	parseCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(parseCtx, binary, input)
	cmd.Stderr = io.Discard
	output, err := cmd.Output()
	if err != nil {
		if errors.Is(parseCtx.Err(), context.DeadlineExceeded) {
			return "", errors.New("Word 文档解析超时")
		}
		return "", errors.New("旧版 Word 文档无法读取")
	}
	if len(output) > maxExtractedText {
		output = output[:maxExtractedText]
	}
	text := strings.TrimSpace(string(output))
	if text == "" {
		return "", errors.New("Word 文档没有可提取文字")
	}
	return text, nil
}
