package main

import (
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
)

// 定义数据存储的目录
const dataDir = "./data/"

// Page 结构体用于模板渲染
type Page struct {
	Title string
	Body  []byte
}

// 从文件加载页面内容
func loadPage(title string) (*Page, error) {
	filename := dataDir + title + ".txt"
	body, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	return &Page{Title: title, Body: body}, nil
}

// 将页面内容保存到文件
func (p *Page) save() error {
	filename := dataDir + p.Title + ".txt"
	// 0600 表示文件权限：只有所有者有读写权限
	return os.WriteFile(filename, p.Body, 0600)
}

// 预先解析和缓存模板，提高性能
var templates = template.Must(template.ParseFiles("./edit.html"))

// 渲染 HTML 模板
func renderTemplate(w http.ResponseWriter, tmpl string, p *Page) {
	err := templates.ExecuteTemplate(w, tmpl+".html", p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// 用于验证 URL 路径的正则表达式，只允许字母和数字
var validPath = regexp.MustCompile("^/([a-zA-Z0-9]+)$")

// 统一的请求处理器
func rootHandler(w http.ResponseWriter, r *http.Request) {
	// 从 URL 中提取剪切板标题
	m := validPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		// 如果是根路径，重定向到一个示例页面
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/welcome", http.StatusFound)
			return
		}
		// 如果路径无效，返回 404
		http.NotFound(w, r)
		return
	}
	title := m[1] // m[1] 是正则表达式捕获的第一个分组，即剪切板标题

	// 根据请求方法（GET/POST）进行分发
	switch r.Method {
	case "GET":
		// 处理查看请求
		p, err := loadPage(title)
		if err != nil {
			// 如果页面（文件）不存在，则创建一个新的空页面
			p = &Page{Title: title}
		}
		renderTemplate(w, "edit", p)
	case "POST":
		// 处理保存请求
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer r.Body.Close()

		p := &Page{Title: title, Body: body}
		err = p.save()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// 返回成功状态码
		w.WriteHeader(http.StatusOK)
	default:
		// 不支持其他 HTTP 方法
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func main() {
	// 启动前，确保 data 目录存在
	if _, err := os.Stat(dataDir); os.IsNotExist(err) {
		log.Println("Creating data directory...")
		os.Mkdir(dataDir, 0755)
	}

	// 注册根处理器
	http.HandleFunc("/", rootHandler)

	err := http.ListenAndServe(":8048", nil)
	if err != nil {
		log.Fatal("ListenAndServe: ", err)
	}
}
