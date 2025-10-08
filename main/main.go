package main

import (
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv" // 引入 strconv 包用于将数字转换为字符串
	"strings"
)

// 定义数据存储的根目录，现在是一个变量，默认值为 "./data/"
// 可以在程序启动时通过环境变量 CLIPBOARD_DATA_DIR 进行覆盖
var dataDir = "./data/"

// FileInfo 结构体用于向模板传递文件信息
type FileInfo struct {
	Name string
	Path string
}

// Page 结构体用于模板渲染，现在包含了文件列表
type Page struct {
	Title string
	Body  []byte
	Files []FileInfo
}

// 获取指定剪切板的主目录路径
func getClipboardPath(title string) string {
	return filepath.Join(dataDir, title)
}

// 获取文本文件的路径
func getTextFilePath(title string) string {
	return filepath.Join(getClipboardPath(title), "main.txt")
}

// 获取文件存放目录的路径
func getFilesDirPath(title string) string {
	return filepath.Join(getClipboardPath(title), "files")
}

// loadPage 从文件系统加载剪切板数据（文本和文件列表）
func loadPage(title string) (*Page, error) {
	// 1. 加载文本内容
	filename := getTextFilePath(title)
	body, err := os.ReadFile(filename)
	// 如果 main.txt 不存在是正常情况，不作为错误返回
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	// 2. 加载文件列表
	filesDir := getFilesDirPath(title)
	dirEntries, err := os.ReadDir(filesDir)
	var files []FileInfo
	// 如果 files 目录存在且可读
	if err == nil {
		for _, entry := range dirEntries {
			if !entry.IsDir() {
				// 创建可供浏览器访问的文件路径
				filePath := filepath.Join("/data", title, "files", entry.Name())
				files = append(files, FileInfo{Name: entry.Name(), Path: filePath})
			}
		}
	} else if !os.IsNotExist(err) {
		// 如果是除了 "目录不存在" 以外的其他错误，则返回错误
		return nil, err
	}

	return &Page{Title: title, Body: body, Files: files}, nil
}

// save 保存文本内容到 main.txt，并确保目录结构存在
func (p *Page) save() error {
	// 确保剪切板的主目录和 files 子目录都存在
	filesPath := getFilesDirPath(p.Title)
	err := os.MkdirAll(filesPath, 0755)
	if err != nil {
		return err
	}

	// 将文本内容写入 main.txt
	filename := getTextFilePath(p.Title)
	return os.WriteFile(filename, p.Body, 0600)
}

// 预先解析和缓存模板
var templates = template.Must(template.ParseFiles("./edit.html"))

// renderTemplate 渲染 HTML 模板
func renderTemplate(w http.ResponseWriter, tmpl string, p *Page) {
	err := templates.ExecuteTemplate(w, tmpl+".html", p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// 用于验证 URL 路径的正则表达式
var validPath = regexp.MustCompile("^/([a-zA-Z0-9]+)$")

// 统一的请求处理器，分发 GET 和 POST 请求
func rootHandler(w http.ResponseWriter, r *http.Request) {
	m := validPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/welcome", http.StatusFound)
			return
		}
		http.NotFound(w, r)
		return
	}
	title := m[1]

	switch r.Method {
	case "GET":
		p, err := loadPage(title)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// 如果页面不存在，创建一个空的 Page 实例以便渲染
		if p == nil {
			p = &Page{Title: title}
		}
		renderTemplate(w, "edit", p)
	case "POST":
		// 根据 Content-Type 判断是文本更新还是文件上传
		contentType := r.Header.Get("Content-Type")
		if strings.HasPrefix(contentType, "multipart/form-data") {
			handleFileUpload(w, r, title)
		} else {
			handleTextUpdate(w, r, title)
		}
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleTextUpdate 处理来自 textarea 的文本保存请求
func handleTextUpdate(w http.ResponseWriter, r *http.Request, title string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusInternalServerError)
		return
	}
	defer r.Body.Close()

	p := &Page{Title: title, Body: body}
	if err = p.save(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleFileUpload 处理文件上传请求
func handleFileUpload(w http.ResponseWriter, r *http.Request, title string) {
	log.Printf("Attempting file upload for clipboard '%s' from %s", title, r.RemoteAddr)
	log.Printf("Upload request content length: %d", r.ContentLength)

	if err := r.ParseMultipartForm(50 << 20); err != nil {
		log.Printf("Error parsing multipart form for '%s': %v", title, err)
		http.Error(w, "File is too large or form is malformed", http.StatusBadRequest)
		return
	}

	file, handler, err := r.FormFile("fileToUpload")
	if err != nil {
		log.Printf("Error retrieving file from form for '%s': %v", title, err)
		http.Error(w, "Error retrieving the file from form", http.StatusInternalServerError)
		return
	}
	defer file.Close()

	filesPath := getFilesDirPath(title)
	if err := os.MkdirAll(filesPath, 0755); err != nil {
		log.Printf("Error creating directory for '%s': %v", title, err)
		http.Error(w, "Could not create upload directory", http.StatusInternalServerError)
		return
	}

	dstPath := filepath.Join(filesPath, handler.Filename)
	dst, err := os.Create(dstPath)
	if err != nil {
		log.Printf("Error creating destination file '%s': %v", dstPath, err)
		http.Error(w, "Could not create destination file", http.StatusInternalServerError)
		return
	}
	defer dst.Close()

	if _, err := io.Copy(dst, file); err != nil {
		log.Printf("Error saving uploaded file '%s': %v", dstPath, err)
		http.Error(w, "Could not save uploaded file", http.StatusInternalServerError)
		return
	}

	log.Printf("Successfully uploaded file '%s' for clipboard '%s'", handler.Filename, title)
	w.WriteHeader(http.StatusCreated)
}

// dataHandler 根据请求方法（GET/DELETE）分发文件操作
func dataHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		serveFileForDownload(w, r)
	case http.MethodDelete:
		handleFileDelete(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleFileDelete 处理删除文件的请求
func handleFileDelete(w http.ResponseWriter, r *http.Request) {
	relativePath := strings.TrimPrefix(r.URL.Path, "/data/")
	fullPath := filepath.Join(dataDir, relativePath)

	log.Printf("Attempting to delete file: %s", fullPath)

	// 安全检查，防止目录遍历攻击
	if strings.Contains(fullPath, "..") {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	// 尝试删除文件
	err := os.Remove(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("File not found for deletion: %s", fullPath)
			http.NotFound(w, r)
		} else {
			log.Printf("Error deleting file '%s': %v", fullPath, err)
			http.Error(w, "Failed to delete file", http.StatusInternalServerError)
		}
		return
	}

	log.Printf("Successfully deleted file: %s", fullPath)
	// 成功删除后返回 204 No Content
	w.WriteHeader(http.StatusNoContent)
}

// serveFileForDownload 强制浏览器下载文件，并提供下载进度
func serveFileForDownload(w http.ResponseWriter, r *http.Request) {
	relativePath := strings.TrimPrefix(r.URL.Path, "/data/")
	fullPath := filepath.Join(dataDir, relativePath)

	if strings.Contains(fullPath, "..") {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	file, err := os.Open(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "Failed to open file", http.StatusInternalServerError)
		}
		return
	}
	defer file.Close()

	fileInfo, err := file.Stat()
	if err != nil {
		http.Error(w, "Failed to retrieve file info", http.StatusInternalServerError)
		return
	}

	filename := filepath.Base(fullPath)

	w.Header().Set("Content-Disposition", "attachment; filename=\""+filename+"\"")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(fileInfo.Size(), 10))

	io.Copy(w, file)
}

func main() {
	envDataDir := os.Getenv("CLIPBOARD_DATA_DIR")
	if envDataDir != "" {
		dataDir = envDataDir
	}
	log.Printf("Using data directory: %s", dataDir)

	if err := os.MkdirAll(dataDir, 0755); err != nil {
		log.Fatalf("Failed to create data directory: %v", err)
	}

	http.HandleFunc("/", rootHandler)
	// 使用新的 dataHandler 来处理所有 /data/ 路径的请求
	http.HandleFunc("/data/", dataHandler)

	log.Println("Starting server on :8048")
	err := http.ListenAndServe(":8048", nil)
	if err != nil {
		log.Fatal("ListenAndServe: ", err)
	}
}
