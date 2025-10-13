package main

import (
	"archive/zip"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var dataDir = "./data/"

// FileNode represents a file or a directory in the tree structure.
type FileNode struct {
	Name     string
	Path     string
	IsDir    bool
	Children []*FileNode
}

// Page structure for template rendering, now using FileNode for a tree view.
type Page struct {
	Title string
	Body  []byte
	Files []*FileNode
}

func getClipboardPath(title string) string {
	return filepath.Join(dataDir, title)
}

func getTextFilePath(title string) string {
	return filepath.Join(getClipboardPath(title), "main.txt")
}

func getFilesDirPath(title string) string {
	return filepath.Join(getClipboardPath(title), "files")
}

// buildFileTree scans the directory and builds a tree of FileNodes.
func buildFileTree(rootPath string) ([]*FileNode, error) {
	rootNode := &FileNode{Name: "root", IsDir: true, Children: []*FileNode{}}
	nodeMap := map[string]*FileNode{rootPath: rootNode}

	err := filepath.WalkDir(rootPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == rootPath {
			return nil // Skip the root directory itself
		}

		parentPath := filepath.Dir(path)
		parent, ok := nodeMap[parentPath]
		if !ok {
			return nil
		}

		// Create a web-accessible path. The 'path' from WalkDir is already relative
		// to the execution directory (e.g., "data/clipboard/files/file.txt").
		// We just need to ensure it starts with a "/" and uses forward slashes for the web.
		webPath := "/" + filepath.ToSlash(path)

		node := &FileNode{
			Name:  d.Name(),
			Path:  webPath,
			IsDir: d.IsDir(),
		}

		if d.IsDir() {
			node.Children = []*FileNode{}
			nodeMap[path] = node
		}
		parent.Children = append(parent.Children, node)
		return nil
	})

	if err != nil {
		return nil, err
	}

	sortTree(rootNode.Children)
	return rootNode.Children, nil
}

// sortTree recursively sorts files and directories.
func sortTree(nodes []*FileNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].IsDir != nodes[j].IsDir {
			return nodes[i].IsDir // Directories first
		}
		return nodes[i].Name < nodes[j].Name
	})
	for _, node := range nodes {
		if node.IsDir {
			sortTree(node.Children)
		}
	}
}

func loadPage(title string) (*Page, error) {
	filename := getTextFilePath(title)
	body, err := os.ReadFile(filename)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	filesDir := getFilesDirPath(title)
	var files []*FileNode
	if _, err := os.Stat(filesDir); !os.IsNotExist(err) {
		files, err = buildFileTree(filesDir)
		if err != nil {
			return nil, err
		}
	}

	return &Page{Title: title, Body: body, Files: files}, nil
}

func (p *Page) save() error {
	filesPath := getFilesDirPath(p.Title)
	err := os.MkdirAll(filesPath, 0755)
	if err != nil {
		return err
	}
	filename := getTextFilePath(p.Title)
	return os.WriteFile(filename, p.Body, 0600)
}

var templates = template.Must(template.ParseFiles("./edit.html"))

func renderTemplate(w http.ResponseWriter, tmpl string, p *Page) {
	err := templates.ExecuteTemplate(w, tmpl+".html", p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

var validPath = regexp.MustCompile("^/([a-zA-Z0-9]+)$")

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
		if p == nil {
			p = &Page{Title: title}
		}
		renderTemplate(w, "edit", p)
	case "POST":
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

func handleFileUpload(w http.ResponseWriter, r *http.Request, title string) {
	if err := r.ParseMultipartForm(50 << 20); err != nil {
		http.Error(w, "File is too large or form is malformed", http.StatusBadRequest)
		return
	}

	file, _, err := r.FormFile("fileToUpload")
	if err != nil {
		http.Error(w, "Error retrieving the file from form", http.StatusInternalServerError)
		return
	}
	defer file.Close()

	relativePath := r.FormValue("relativePath")
	if relativePath == "" {
		http.Error(w, "Missing relative path", http.StatusBadRequest)
		return
	}
	cleanedPath := filepath.Clean(relativePath)
	if strings.HasPrefix(cleanedPath, "..") {
		http.Error(w, "Invalid file path", http.StatusBadRequest)
		return
	}

	clipboardFilesPath := getFilesDirPath(title)
	dstPath := filepath.Join(clipboardFilesPath, cleanedPath)

	if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
		http.Error(w, "Could not create directory structure", http.StatusInternalServerError)
		return
	}

	dst, err := os.Create(dstPath)
	if err != nil {
		http.Error(w, "Could not create destination file", http.StatusInternalServerError)
		return
	}
	defer dst.Close()

	if _, err := io.Copy(dst, file); err != nil {
		http.Error(w, "Could not save uploaded file", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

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

func handleFileDelete(w http.ResponseWriter, r *http.Request) {
	// Re-construct the filesystem path from the URL path.
	// r.URL.Path will be "/data/clipboard/files/file.txt". We need "data/clipboard/files/file.txt".
	fullPath := filepath.Join(".", r.URL.Path)

	if strings.Contains(fullPath, "..") {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	fi, err := os.Stat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "Failed to stat path", http.StatusInternalServerError)
		}
		return
	}

	if fi.IsDir() {
		err = os.RemoveAll(fullPath)
	} else {
		err = os.Remove(fullPath)
	}

	if err != nil {
		http.Error(w, "Failed to delete", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveFileForDownload handles single file downloads with explicit headers.
func serveFileForDownload(w http.ResponseWriter, r *http.Request) {
	// Re-construct the filesystem path from the URL path.
	fullPath := filepath.Join(".", r.URL.Path)

	if strings.Contains(fullPath, "..") {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	file, err := os.Open(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			http.NotFound(w, r)
		} else {
			log.Printf("Failed to open file '%s': %v", fullPath, err)
			http.Error(w, "Failed to open file", http.StatusInternalServerError)
		}
		return
	}
	defer file.Close()

	fileInfo, err := file.Stat()
	if err != nil {
		log.Printf("Failed to stat file '%s': %v", fullPath, err)
		http.Error(w, "Failed to retrieve file info", http.StatusInternalServerError)
		return
	}

	// Set headers to force download and provide file info
	w.Header().Set("Content-Disposition", "attachment; filename=\""+fileInfo.Name()+"\"")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(fileInfo.Size(), 10))

	// Stream the file content to the response
	_, err = io.Copy(w, file)
	if err != nil {
		log.Printf("Error streaming file '%s' to response: %v", fullPath, err)
	}
}

func handleArchiveDownload(w http.ResponseWriter, r *http.Request) {
	// Get the path from URL, e.g., "/download-archive/data/clipboard/files/folder"
	requestPath := strings.TrimPrefix(r.URL.Path, "/download-archive")
	// Re-construct the filesystem path, e.g., "data/clipboard/files/folder"
	fullPath := filepath.Join(".", requestPath)

	if strings.Contains(fullPath, "..") {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	log.Printf("Archive request for cleaned path: %s", fullPath)

	fi, err := os.Stat(fullPath)
	if err != nil || !fi.IsDir() {
		log.Printf("Error stating directory or path is not a directory for '%s': %v", fullPath, err)
		http.Error(w, "Path is not a valid directory", http.StatusBadRequest)
		return
	}

	zipFileName := fi.Name() + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+zipFileName+"\"")

	zipWriter := zip.NewWriter(w)
	defer zipWriter.Close()

	err = filepath.Walk(fullPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path == fullPath {
			return nil
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name, err = filepath.Rel(fullPath, path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			header.Name += "/"
		}
		writer, err := zipWriter.CreateHeader(header)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			defer file.Close()
			_, err = io.Copy(writer, file)
		}
		return err
	})

	if err != nil {
		log.Printf("Error during zip creation for '%s': %v", fullPath, err)
	}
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
	http.HandleFunc("/data/", dataHandler)
	http.HandleFunc("/download-archive/", handleArchiveDownload)

	log.Println("Starting server on :8048")
	err := http.ListenAndServe(":8048", nil)
	if err != nil {
		log.Fatal("ListenAndServe: ", err)
	}
}
