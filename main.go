package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/pbkdf2"
	_ "golang.org/x/image/webp"
)

var fileMutex sync.Mutex
var sessionMutex sync.Mutex
var sessions = make(map[string]string)

type Report struct {
	Reporter   string
	Reported   string
	Reason     string
	Date       string
	Evidence   string
	ReportType string
}

func findServerByInvite(invite string) (string, error) {
	files, err := os.ReadDir("./db/chans/meta")
	if err != nil {
		return "", err
	}

	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".meta.txt") {
			continue
		}

		path := "./db/chans/meta/" + file.Name()

		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}

		for _, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) == "INVITE:"+invite {
				return strings.TrimSuffix(file.Name(), ".meta.txt"), nil
			}
		}
	}

	return "", os.ErrNotExist
}

func sendmsg(w http.ResponseWriter, r *http.Request) {
	// if r.Method != http.MethodGet {
	// 	http.Error(w, "Method not allowed", 405)
	// 	return
	// }

	// fileMutex.Lock()
	// defer fileMutex.Unlock()

	// file, err := os.ReadFile("./db/msgs.txt")
	// if err != nil {
	// 	http.Error(w, "Couldn't read messages", 500)
	// 	return
	// }

	// w.Header().Set("Content-Type", "text/plain")
	// w.Write(file)

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	sv_name := r.URL.Query().Get("server")
	chan_name := r.URL.Query().Get("channel")

	if sv_name == "" || chan_name == "" {
		http.Error(w, "MISSING SOMETHING...", 400)
		return
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	msgPath := "./db/chans/chantxt/" + sv_name + "." + chan_name + ".txt"

	file, err := os.ReadFile(msgPath)
	if err != nil {
		if err == os.ErrNotExist {
			http.Error(w, "idk the number i shall put-", 404)
			return
		}
		http.Error(w, "Doesnt exist (same problem)", 500)
		return
	}

	w.Header().Set("Content-Type", "text/plain")
	w.Write(file)
}

func getsendmsg(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	msg := r.FormValue("msg")
	sv_name := r.FormValue("server")
	chan_name := r.FormValue("channel")

	if sv_name == "" || chan_name == "" {
		http.Error(w, "Missing server or channel", 400)
		return
	}

	user, authenticated := getSession(r)
	if !authenticated {
		http.Error(w, "You are not logged in", 401)
		return
	}

	if strings.TrimSpace(msg) == "" {
		http.Error(w, "Missing message", 400)
		return
	}

	owner, channelType, err := getChannelInfo(sv_name, chan_name)
	if err != nil {
		http.Error(w, "Channel not found", 404)
		return
	}

	if channelType != "CHAT" && channelType != "ANNC" {
		http.Error(w, "Invalid channel type", 400)
		return
	}

	if channelType == "ANNC" {
		isGlobalOwner := checkRank(user) == 3
		isServerOwner := user == owner

		if !isGlobalOwner && !isServerOwner {
			http.Error(w, "Only the server owner or global OWNER can send announcements", 403)
			return
		}
	}

	msgPath := "./db/chans/chantxt/" + sv_name + "." + chan_name + ".txt"

	fileMutex.Lock()
	defer fileMutex.Unlock()

	file, err := os.Open("./db/muted.txt")
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, "Couldn't read mute list", 500)
		return
	}

	if err == nil {
		scanner := bufio.NewScanner(file)

		for scanner.Scan() {
			if strings.TrimSpace(scanner.Text()) == user {
				file.Close()
				http.Error(w, "You are muted", 403)
				return
			}
		}

		if err := scanner.Err(); err != nil {
			file.Close()
			http.Error(w, "Failed to read mute list", 500)
			return
		}

		file.Close()
	}

	now := time.Now()

	printtxt := fmt.Sprintf(
		"[%02d:%02d:%02d] %s: %s",
		now.Hour(), now.Minute(), now.Second(), user, msg,
	)

	file, err = os.OpenFile(
		msgPath,
		os.O_APPEND|os.O_CREATE|os.O_WRONLY,
		0644,
	)

	if err != nil {
		http.Error(w, "Couldn't save message", 500)
		return
	}
	defer file.Close()

	if _, err := fmt.Fprintln(file, printtxt); err != nil {
		http.Error(w, "Couldn't save message", 500)
		return
	}

	fmt.Println(printtxt)
}

func getChannelInfo(server, channel string) (string, string, error) {
	if server == "" || channel == "" || strings.ContainsAny(server+channel, `/\:`) || filepath.Base(server) != server || filepath.Base(channel) != channel {
		return "", "", fmt.Errorf("Invalid server or channel.")
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	metaPath := "./db/chans/meta/" + server + ".meta.txt"

	data, err := os.ReadFile(metaPath)
	if err != nil {
		return "", "", err
	}

	owner := ""
	chantype := ""

	for _, line := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(line)

		if strings.HasPrefix(line, "OWNER:") {
			owner = strings.TrimPrefix(line, "OWNER:")
		}

		if strings.HasPrefix(line, "CHANNEL:") {
			parts := strings.SplitN(line, ":", 4)

			if len(parts) != 4 {
				continue
			}

			if parts[1] == channel {
				chantype = parts[2]
				break
			}
		}
	}

	if owner == "" || chantype == "" {
		return "", "", fmt.Errorf("channel or owner not found")
	}
	return owner, chantype, nil
}

func checkbanned(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	user := r.FormValue("user")

	fileMutex.Lock()
	defer fileMutex.Unlock()

	file, err := os.Open("./db/banned.txt")
	if err != nil {
		http.Error(w, "Couldn't read ban list", 500)
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)

	for scanner.Scan() {
		if scanner.Text() == user {
			http.Error(w, "banned", 200)
			return
		}
	}

	if err := scanner.Err(); err != nil {
		http.Error(w, "Failed to read ban list", 500)
		return
	}

	http.Error(w, "notbanned!", 404)
}

func changeUserthings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "You are not logged in.", 401)
		return
	}

	isMultipart := strings.HasPrefix(
		r.Header.Get("Content-Type"),
		"multipart/form-data",
	)

	if isMultipart {
		err := r.ParseMultipartForm(6 << 20)
		if err != nil {
			http.Error(w, "Invalid upload.", 400)
			return
		}
	} else {
		err := r.ParseForm()
		if err != nil {
			http.Error(w, "Invalid form.", 400)
			return
		}
	}

	displayName := strings.TrimSpace(r.FormValue("display_name"))
	fmt.Println("RECEIVED:", displayName)

	if displayName == user || displayName == "" {
		displayName = "nil"
	}

	if len(displayName) > 32 || strings.ContainsAny(displayName, ":\r\n") {
		http.Error(w, "Invalid display name.", 400)
		return
	}

	pictureName := ""

	if isMultipart {
		file, header, err := r.FormFile("pfp")

		if err == nil {
			defer file.Close()

			if header.Size > 5*1024*1024 {
				http.Error(w, "Image is too large.", 400)
				return
			}

			imageData, err := io.ReadAll(file)
			if err != nil {
				http.Error(w, "Couldn't read image.", 400)
				return
			}

			_, format, err := image.DecodeConfig(bytes.NewReader(imageData))
			if err != nil {
				http.Error(w, "Invalid image.", 400)
				return
			}

			extension := ""

			switch format {
			case "png":
				extension = ".png"
			case "jpeg":
				extension = ".jpg"
			case "webp":
				extension = ".webp"
			default:
				http.Error(w, "Unsupported image format.", 400)
				return
			}

			randomBytes := make([]byte, 16)
			_, err = rand.Read(randomBytes)
			if err != nil {
				http.Error(w, "Couldn't generate filename.", 500)
				return
			}

			pictureName = hex.EncodeToString(randomBytes) + extension

			err = os.MkdirAll("./db/profiles", 0755)
			if err != nil {
				http.Error(w, "Couldn't create profile directory.", 500)
				return
			}

			err = os.WriteFile("./db/profiles/"+pictureName, imageData, 0644)
			if err != nil {
				http.Error(w, "Couldn't save image.", 500)
				return
			}

		} else if err != http.ErrMissingFile {
			fmt.Println("IMAGE UPLOAD ERROR:", err)
			http.Error(w, "Couldn't receive image.", 400)
			return
		}
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	data, err := os.ReadFile("./db/displays.txt")
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, "Couldn't read profile data.", 500)
		return
	}

	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")

	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}

	found := false

	for i, line := range lines {
		parts := strings.SplitN(line, ":", 3)

		if len(parts) != 3 {
			continue
		}

		fmt.Printf("SAVED USER: %q | SESSION USER: %q\n", parts[0], user)

		if parts[0] != user {
			continue
		}

		parts[1] = displayName

		if pictureName != "" {
			parts[2] = pictureName
		}

		lines[i] = strings.Join(parts, ":")
		found = true
		break
	}

	if !found {
		if pictureName == "" {
			pictureName = "nil"
		}

		lines = append(lines, user+":"+displayName+":"+pictureName)
	}

	err = os.WriteFile(
		"./db/displays.txt",
		[]byte(strings.Join(lines, "\n")),
		0600,
	)

	if err != nil {
		http.Error(w, "Couldn't save profile data.", 500)
		return
	}

	saved, _ := os.ReadFile("./db/displays.txt")

	fmt.Println("FILE AFTER SAVE:")
	fmt.Println(string(saved))

	fmt.Fprintln(w, "Profile updated!")
	fmt.Println("Finito...")
}

func displayCosmetics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	user := r.URL.Query().Get("user")
	data, err := os.ReadFile("./db/displays.txt")
	if err != nil {
		http.Error(w, "Could not read displays.", 500)
		return
	}

	lines := strings.Split(string(data), "\n")

	for _, index := range lines {
		line := strings.SplitN(index, ":", 3)

		if len(line) != 3 {
			continue
		}

		if line[0] == user {
			displayName := line[1]

			if displayName == "nil" || displayName == "" {
				displayName = user
			}

			fmt.Fprintln(w, displayName)
			return
		}
	}

	http.Error(w, "Doesn't exist.", 404)
}

func displayPfp(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	user := r.URL.Query().Get("user")

	file, err := os.ReadFile("./db/displays.txt")
	if err != nil {
		http.Error(w, "Could not read displays.", 500)
		return
	}

	filename := "nil"

	lines := strings.Split(string(file), "\n")
	for _, line := range lines {
		index := strings.SplitN(line, ":", 3)
		if len(index) != 3 {
			continue
		}

		if index[0] == user {
			filename = strings.TrimSpace(index[2])
			break
		}
	}

	if filename == "nil" {
		http.Error(w, "Couldn't find profile picture.", 404)
		return
	}

	imageBytes, err := os.ReadFile("./db/profiles/" + filename)
	if err != nil {
		http.Error(w, "Could not read profile picture.", 404)
		return
	}

	contentType := http.DetectContentType(imageBytes)
	w.Header().Set("Content-Type", contentType)
	w.Write(imageBytes)
}

func generateSalt() (string, error) {
	salt := make([]byte, 16)

	_, err := rand.Read(salt)
	if err != nil {
		return "", err
	}

	return hex.EncodeToString(salt), nil
}

func hashPassword(password, salt string) string {
	hash := pbkdf2.Key(
		[]byte(password),
		[]byte(salt),
		600000,
		32,
		sha256.New,
	)

	return hex.EncodeToString(hash)
}

func createSession(username string) (string, error) {
	tokenBytes := make([]byte, 32)

	_, err := rand.Read(tokenBytes)
	if err != nil {
		return "", err
	}

	token := hex.EncodeToString(tokenBytes)

	sessionMutex.Lock()
	sessions[token] = username
	sessionMutex.Unlock()

	return token, nil
}

func getSession(r *http.Request) (string, bool) {
	cookie, err := r.Cookie("talkify_session")
	if err != nil {
		return "", false
	}

	sessionMutex.Lock()
	username, exists := sessions[cookie.Value]
	sessionMutex.Unlock()

	return username, exists
}

func mute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	user := r.URL.Query().Get("user")

	usern, auth := getSession(r)
	if !auth {
		http.Error(w, "Not logged in.", 401)
		return
	}

	fmt.Println("SESSION USER:", usern)
	fmt.Println("RANK:", checkRank(usern))

	if checkRank(usern) != 3 {
		http.Error(w, "Forbidden.", 403)
		return
	}

	if user == "" || strings.ContainsAny(user, ":\n\r") {
		http.Error(w, "Invalid username.", 400)
		return
	}

	if user == usern {
		http.Error(w, "You can't mute yourself.", 400)
		return
	}

	file, err := os.OpenFile("./db/muted.txt", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		http.Error(w, "Couldn't open mute file.", 500)
		return
	}
	defer file.Close()

	if _, err := fmt.Fprintln(file, user); err != nil {
		http.Error(w, "Couldn't save mute.", 500)
		return
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintln(w, "User muted.")
}

func ban(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	user := r.URL.Query().Get("user")

	usern, auth := getSession(r)
	if !auth {
		http.Error(w, "Not logged in.", 401)
		return
	}

	fmt.Println("SESSION USER:", usern)
	fmt.Println("RANK:", checkRank(usern))

	if checkRank(usern) != 3 {
		http.Error(w, "Forbidden.", 403)
		return
	}

	if user == "" || strings.ContainsAny(user, ":\n\r") {
		http.Error(w, "Invalid username.", 400)
		return
	}

	if user == usern {
		http.Error(w, "You can't ban yourself.", 400)
		return
	}

	file, err := os.OpenFile("./db/banned.txt", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		http.Error(w, "Couldn't open ban file.", 500)
		return
	}
	defer file.Close()

	if _, err := fmt.Fprintln(file, user); err != nil {
		http.Error(w, "Couldn't save ban.", 500)
		return
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintln(w, "User banned.")
}

func checkRank(user string) int {
	if user == "" || strings.ContainsAny(user, ":\n\r") {
		return 0
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	file, err := os.ReadFile("./db/ranks.txt")
	if err != nil {
		if os.IsNotExist(err) {
			return 1
		}
		return 0
	}

	lines := strings.Split(string(file), "\n")

	for _, line := range lines {
		line = strings.TrimSpace(line)

		index := strings.Split(line, ":")

		if len(index) != 2 {
			continue
		}

		username := strings.TrimSpace(index[0])
		rank := strings.TrimSpace(index[1])

		if user == username {
			switch rank {
			case "ROYALE":
				return 2
			case "OWNER":
				return 3
			}
		}
	}

	return 1
}

func getRank(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	username := strings.TrimSpace(r.URL.Query().Get("user"))

	if username == "" || strings.ContainsAny(username, ":\r\n") {
		http.Error(w, "Invalid username.", 400)
		return
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	file, err := os.Open("./db/ranks.txt")
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprint(w, "MEMBER")
			return
		}

		http.Error(w, "Couldn't read ranks.", 500)
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)

	for scanner.Scan() {
		parts := strings.SplitN(scanner.Text(), ":", 2)

		if len(parts) != 2 {
			continue
		}

		if parts[0] == username {
			rank := strings.TrimSpace(parts[1])

			if rank == "OWNER" || rank == "ROYALE" {
				fmt.Fprint(w, rank)
				return
			}
		}
	}

	if err := scanner.Err(); err != nil {
		http.Error(w, "Couldn't read ranks.", 500)
		return
	}

	fmt.Fprint(w, "MEMBER")
}

func checkSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}

	user, authenticated := getSession(r)

	if !authenticated {
		http.Error(w, "No active session", http.StatusUnauthorized)
		return
	}

	fmt.Fprint(w, user)
}

func login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not Allowed!", http.StatusMethodNotAllowed)
		return
	}

	user := strings.TrimSpace(r.FormValue("user"))
	password := r.FormValue("pass")

	if user == "" || password == "" {
		http.Error(w, "Missing Details.", http.StatusBadRequest)
		return
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	data, err := os.ReadFile("./db/registry.txt")
	if err != nil {
		http.Error(w, "Error reading registry", http.StatusUnauthorized)
		return
	}

	lines := strings.Split(string(data), "\n")

	for _, index := range lines {
		parts := strings.SplitN(index, ":", 3)

		if len(parts) != 3 {
			continue
		}

		if !strings.EqualFold(parts[0], user) {
			continue
		}

		salt := parts[1]
		storedHash := parts[2]

		submittedHash := hashPassword(password, salt)

		if subtle.ConstantTimeCompare(
			[]byte(submittedHash),
			[]byte(storedHash),
		) == 1 {
			token, err := createSession(parts[0])
			if err != nil {
				http.Error(w, "Could not create session", 500)
				return
			}

			http.SetCookie(w, &http.Cookie{
				Name:     "talkify_session",
				Value:    token,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
				MaxAge:   86400,
			})

			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, "Login successful!")
			return
		}

		break
	}

	http.Error(w, "Invalido. [Login unsuccessful]", http.StatusUnauthorized)
}

func createChan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed!", http.StatusMethodNotAllowed)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	chan_name := r.FormValue("chan")

	if chan_name == "" {
		http.Error(w, "Server name is required!", http.StatusBadRequest)
		return
	}

	if strings.ContainsAny(chan_name, `/\:.`) {
		http.Error(w, "Invalid server name!", http.StatusBadRequest)
		return
	}

	if err := os.MkdirAll("./db/chans/meta", 0755); err != nil {
		http.Error(w, "Couldn't create directory", http.StatusInternalServerError)
		return
	}

	file := "./db/chans/meta/" + chan_name + ".meta.txt"

	if _, err := os.Stat(file); err == nil {
		http.Error(w, "Server already exists!", http.StatusConflict)
		return
	} else if !os.IsNotExist(err) {
		http.Error(w, "Couldn't check server", http.StatusInternalServerError)
		return
	}

	inviteBytes := make([]byte, 16)
	if _, err := rand.Read(inviteBytes); err != nil {
		http.Error(w, "Couldn't generate invite link", http.StatusInternalServerError)
		return
	}

	inviteCode := hex.EncodeToString(inviteBytes)
	inviteLink := "talkify://join/" + inviteCode

	file_starter_meta := "OWNER:" + user +
		"\nINVITE:" + inviteLink +
		"\nranks:DEFAULT\nOWNER:OWNER\nCHANNEL:general:CHAT:nil\n"

	fmt.Println("Creating:", file)
	fmt.Println("Writing:", file_starter_meta)

	err := os.WriteFile(file, []byte(file_starter_meta), 0644)
	if err != nil {
		fmt.Println("WRITE ERROR:", err)
		http.Error(w, "Couldn't create server", http.StatusInternalServerError)
		return
	}

	content, err := os.ReadFile(file)
	if err != nil {
		fmt.Println("READ ERROR:", err)
		return
	}

	fmt.Println("SAVED CONTENT:", string(content))

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Server created!"))
}

func listServers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	files, err := os.ReadDir("./db/chans/meta/")
	if err != nil {
		http.Error(w, "Couldn't read servers.", 500)
		return
	}

	for _, file := range files {
		if file.IsDir() {
			continue
		}

		name := file.Name()

		if strings.HasSuffix(name, ".meta.txt") {
			server := strings.TrimSuffix(name, ".meta.txt")
			fmt.Fprintln(w, server)
		}
	}
}

func listChansv(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", 405)
	}

	sv_name := r.URL.Query().Get("server")

	file, err := os.ReadDir("./db/chans/meta/")
	if err != nil {
		http.Error(w, "Couldnt read ig.", 401)
		return
	}

	found := false
	for _, filer := range file {
		fname := strings.TrimSuffix(filer.Name(), ".meta.txt")

		if fname == sv_name {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "Server doesnt exist.", http.StatusNotFound)
		return
	}
	metaPath := "./db/chans/meta/" + sv_name + ".meta.txt"

	content, err := os.ReadFile(metaPath)
	if err != nil {
		http.Error(w, "Couldn't read server metadata.", 500)
		return
	}

	for _, line := range strings.Split(string(content), "\n") {
		if strings.HasPrefix(line, "CHANNEL:") {
			fmt.Fprintln(w, strings.TrimPrefix(line, "CHANNEL:"))
		}
	}
}

func addChansv(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	urlv := strings.Split(r.URL.Path, "/")

	if len(urlv) != 7 {
		http.Error(w, "Invalid URL.", 400)
		return
	}

	sv_name := urlv[3]
	chan_name := urlv[4]
	chan_type := urlv[5]
	chan_category := urlv[6]

	if sv_name == "" || chan_name == "" {
		http.Error(w, "Missing server or channel name.", 400)
		return
	}

	if strings.ContainsAny(sv_name+chan_name+chan_category, ":/\\\r\n") {
		http.Error(w, "Invalid characters.", 400)
		return
	}

	if chan_type != "CHAT" && chan_type != "ANNC" {
		http.Error(w, "Invalid channel type.", 400)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "Unauthorized.", 401)
		return
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	files, err := os.ReadDir("./db/chans/meta/")
	if err != nil {
		http.Error(w, "Could not read metadata folder.", 500)
		return
	}

	found := false

	for _, file := range files {
		if file.Name() == sv_name+".meta.txt" && !file.IsDir() {
			found = true
			break
		}
	}

	if !found {
		http.Error(w, "Server doesn't exist.", 404)
		return
	}

	metaPath := "./db/chans/meta/" + sv_name + ".meta.txt"

	content, err := os.ReadFile(metaPath)
	if err != nil {
		http.Error(w, "Couldn't read server metadata.", 500)
		return
	}

	meta := string(content)
	lines := strings.Split(meta, "\n")

	owner := ""
	categoryExists := chan_category == "nil"

	for _, line := range lines {
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "OWNER:") && owner == "" {
			owner = strings.TrimPrefix(line, "OWNER:")
		}

		if line == "CATEGORY:"+chan_category {
			categoryExists = true
		}

		parts := strings.Split(line, ":")

		if len(parts) >= 2 && parts[0] == "CHANNEL" && parts[1] == chan_name {
			http.Error(w, "Channel already exists.", 409)
			return
		}
	}

	if owner != user {
		http.Error(w, "You don't own this server.", 403)
		return
	}

	if !categoryExists {
		http.Error(w, "Category doesn't exist.", 404)
		return
	}

	meta = strings.TrimRight(meta, "\r\n")
	meta += "\nCHANNEL:" + chan_name + ":" + chan_type + ":" + chan_category + "\n"

	err = os.WriteFile(metaPath, []byte(meta), 0644)
	if err != nil {
		http.Error(w, "Couldn't save metadata.", 500)
		return
	}

	bytef := "./db/chans/chantxt/" + sv_name + "." + chan_name + ".txt"
	err = os.WriteFile(bytef, []byte(""), 0644)
	if err != nil {
		http.Error(w, "Couldnt Make file!", 500)
		return
	}

	w.WriteHeader(http.StatusCreated)
	fmt.Fprint(w, "Channel created!")
}

func addCategory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	urlv := strings.Split(r.URL.Path, "/")

	if len(urlv) != 5 {
		http.Error(w, "Invalid URL.", 400)
		return
	}

	sv_name := urlv[3]
	category_name := urlv[4]

	if sv_name == "" || category_name == "" {
		http.Error(w, "Missing server or category name.", 400)
		return
	}

	if strings.ContainsAny(sv_name+category_name, ":/\\\r\n") {
		http.Error(w, "Invalid characters.", 400)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "Unauthorized.", 401)
		return
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	files, err := os.ReadDir("./db/chans/meta/")
	if err != nil {
		http.Error(w, "Could not read metadata folder.", 500)
		return
	}

	found := false

	for _, file := range files {
		if file.Name() == sv_name+".meta.txt" && !file.IsDir() {
			found = true
			break
		}
	}

	if !found {
		http.Error(w, "Server doesn't exist.", 404)
		return
	}

	metaPath := "./db/chans/meta/" + sv_name + ".meta.txt"

	content, err := os.ReadFile(metaPath)
	if err != nil {
		http.Error(w, "Couldn't read server metadata.", 500)
		return
	}

	meta := string(content)
	lines := strings.Split(meta, "\n")

	owner := ""

	for _, line := range lines {
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "OWNER:") && owner == "" {
			owner = strings.TrimPrefix(line, "OWNER:")
		}

		if line == "CATEGORY:"+category_name {
			http.Error(w, "Category already exists.", 409)
			return
		}
	}

	if owner != user {
		http.Error(w, "You don't own this server.", 403)
		return
	}

	meta = strings.TrimRight(meta, "\r\n")
	meta += "\nCATEGORY:" + category_name + "\n"

	err = os.WriteFile(metaPath, []byte(meta), 0644)
	if err != nil {
		http.Error(w, "Couldn't save metadata.", 500)
		return
	}

	w.WriteHeader(http.StatusCreated)
	fmt.Fprint(w, "Category created!")
}

func register(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	username := strings.TrimSpace(r.FormValue("user"))
	pass := r.FormValue("pass")

	if username == "" || pass == "" {
		http.Error(w, "Username/password is empty", 400)
		return
	}

	if len(username) > 32 || len(pass) > 128 ||
		strings.ContainsAny(username, ":\r\n") {
		http.Error(w, "Invalid username or password length", 400)
		return
	}

	fileMutex.Lock()
	defer fileMutex.Unlock()

	users, err := os.ReadFile("./db/registry.txt")
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, "Couldn't read registry", 500)
		return
	}

	for _, line := range strings.Split(string(users), "\n") {
		parts := strings.Split(strings.TrimSpace(line), ":")
		if len(parts) == 3 && strings.EqualFold(parts[0], username) {
			http.Error(w, "Username already exists", 409)
			return
		}
	}

	salt, err := generateSalt()
	if err != nil {
		http.Error(w, "Salt generation failed", 500)
		return
	}

	passhash := hashPassword(pass, salt)
	entry := username + ":" + salt + ":" + passhash + "\n"

	file, err := os.OpenFile(
		"./db/registry.txt",
		os.O_APPEND|os.O_CREATE|os.O_WRONLY,
		0600,
	)
	if err != nil {
		http.Error(w, "Couldn't open registry", 500)
		return
	}
	defer file.Close()

	if _, err := file.WriteString(entry); err != nil {
		http.Error(w, "Couldn't save account", 500)
		return
	}

	user_joinedsvfiles := "./db/chans/joined/" + username + ".txt"

	err = os.WriteFile(user_joinedsvfiles, []byte("officialTalkify"), 0644)
	if err != nil {
		http.Error(w, "Error! (User_joinsvfiles - line 1295)", 401)
		return
	}

	w.WriteHeader(http.StatusCreated)
	fmt.Fprintln(w, "Created account!")
}

func addChan(w http.ResponseWriter, r *http.Request) {
	fmt.Println("ADDCHAN CALLED")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	chan_name := r.URL.Query().Get("channel")
	if chan_name == "" {
		http.Error(w, "Channel name is required.", 400)
		return
	}

	file := "./db/chans/" + chan_name + ".meta.txt"
	fmt.Println("CHANNEL:", chan_name)
	fmt.Println("FILE:", file)

	err := os.WriteFile(file, []byte(""), 0644)
	if err != nil {
		http.Error(w, "Couldn't create channel file.", 500)
		return
	}

	fmt.Fprintln(w, "Channel created!")
}

func getServerOwner(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}

	server := r.URL.Query().Get("server")

	if server == "" || filepath.Base(server) != server {
		http.Error(w, "Invalid server", 400)
		return
	}

	data, err := os.ReadFile("./db/chans/meta/" + server + ".meta.txt")
	if err != nil {
		http.Error(w, "Server not found", 404)
		return
	}

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "OWNER:") {
			fmt.Fprint(w, strings.TrimPrefix(line, "OWNER:"))
			return
		}
	}

	http.Error(w, "Owner not found", 404)
}

func addReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "You are not authenticated/Logged in!", http.StatusUnauthorized)
		return
	}

	rep_u := r.FormValue("user")
	date := time.Now().Format("2006-01-02")
	msg := r.FormValue("report_evidence")
	reson := r.FormValue("reason")

	txt := "[" + user + " : reporter]\n"
	txt += "[" + rep_u + " : reported]\n\n"
	txt += user + ":report:" + reson + ":" + date + ":" + rep_u + ":" + msg + "\n\n"

	file, err := os.OpenFile("reports.txt", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		http.Error(w, "Couldn't save report.", 500)
		return
	}
	defer file.Close()

	_, err = file.WriteString(txt)
	if err != nil {
		http.Error(w, "Couldn't save report.", 500)
		return
	}
}

func readReport(w http.ResponseWriter, r *http.Request) {
	var reports []Report

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "You aint logged in!!", http.StatusUnauthorized)
		return
	}

	if user != "parsa_sh" {
		http.Error(w, "You arent allowed, wtf?", http.StatusForbidden)
		return
	}

	file, err := os.ReadFile("./db/reports.txt")
	if err != nil {
		return
	}

	lines := strings.Split(string(file), "\n")

	for _, line := range lines {
		index := strings.SplitN(line, ":", 6)
		if len(index) != 6 {
			continue
		}

		reporter := index[0]
		reportType := index[1]
		reason := index[2]
		date := index[3]
		reported := index[4]
		evidence := index[5]

		if reportType != "report" {
			continue
		}

		reports = append(reports, Report{
			Reporter:   reporter,
			Reported:   reported,
			Reason:     reason,
			Date:       date,
			Evidence:   evidence,
			ReportType: reportType,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(reports)
}

func checkChan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "You are not logged in.", http.StatusUnauthorized)
		return
	}

	data, err := os.ReadFile("./db/chans/joined/" + user + ".txt")
	if err != nil {
		http.Error(w, "Couldn't read joined channels", 500)
		return
	}

	fmt.Fprintln(w, string(data))
}

func joinChan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "You are not logged in.", http.StatusUnauthorized)
		return
	}

	invite_link := strings.TrimPrefix(r.URL.Path, "/chan/join/")

	if invite_link == "" || strings.Contains(invite_link, "/") {
		http.Error(w, "Invalid invite link", http.StatusBadRequest)
		return
	}

	server, err := findServerByInvite(invite_link)
	if err != nil {
		http.Error(w, "Invalid invite link", http.StatusNotFound)
		return
	}

	metaFile := "./db/chans/meta/" + server + ".meta.txt"

	metaData, err := os.ReadFile(metaFile)
	if err != nil {
		http.Error(w, "Couldn't read server metadata", 500)
		return
	}

	userLine := "USER:" + user

	if !strings.Contains("\n"+string(metaData), "\n"+userLine+"\n") &&
		!strings.HasSuffix(string(metaData), userLine) {

		file, err := os.OpenFile(metaFile, os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			http.Error(w, "Couldn't open server metadata", 500)
			return
		}

		_, err = fmt.Fprintln(file, userLine)
		file.Close()

		if err != nil {
			http.Error(w, "Couldn't save user to server metadata", 500)
			return
		}
	}

	if err := os.MkdirAll("./db/chans/joined", 0755); err != nil {
		http.Error(w, "Couldn't create joined directory", 500)
		return
	}

	userjoined := "./db/chans/joined/" + user + ".txt"

	joinedData, err := os.ReadFile(userjoined)
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, "Couldn't read joined servers", 500)
		return
	}

	alreadyJoined := false
	for _, line := range strings.Split(string(joinedData), "\n") {
		if strings.TrimSpace(line) == server {
			alreadyJoined = true
			break
		}
	}

	if !alreadyJoined {
		file, err := os.OpenFile(userjoined, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			http.Error(w, "Couldn't open joined servers file", 500)
			return
		}

		_, err = fmt.Fprintln(file, server)
		file.Close()

		if err != nil {
			http.Error(w, "Couldn't save joined server", 500)
			return
		}
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintln(w, "Successfully joined server!")
}

func leaveServer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", 405)
		return
	}

	link := strings.TrimPrefix(r.URL.Path, "/chan/leave/")
	if link == "" || strings.ContainsAny(link, `/\`) {
		http.Error(w, "Invalid server.", 400)
		return
	}

	user, auth := getSession(r)
	if !auth {
		http.Error(w, "You are not logged in.", http.StatusUnauthorized)
		return
	}

	joinedFile := "./db/chans/joined/" + user + ".txt"
	file, err := os.ReadFile(joinedFile)
	if err != nil {
		http.Error(w, "Couldn't open joined file.", 500)
		return
	}

	var newLine []string
	fileLine := strings.Split(string(file), "\n")
	found := false

	for _, line := range fileLine {
		line = strings.TrimSpace(line)

		if line == link {
			found = true
			continue
		}

		if line != "" {
			newLine = append(newLine, line)
		}
	}

	if !found {
		http.Error(w, "You didn't join the server.", 404)
		return
	}

	metaFile := "./db/chans/meta/" + link + ".meta.txt"
	metaData, err := os.ReadFile(metaFile)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "Server doesn't exist.", 404)
			return
		}
		http.Error(w, "Couldn't read server metadata.", 500)
		return
	}

	var newMeta []string

	for _, line := range strings.Split(string(metaData), "\n") {
		line = strings.TrimSpace(line)

		if line == "USER:"+user {
			continue
		}

		if line != "" {
			newMeta = append(newMeta, line)
		}
	}

	err = os.WriteFile(metaFile, []byte(strings.Join(newMeta, "\n")+"\n"), 0644)
	if err != nil {
		http.Error(w, "Couldn't save server metadata.", 500)
		return
	}

	err = os.WriteFile(joinedFile, []byte(strings.Join(newLine, "\n")+"\n"), 0644)
	if err != nil {
		http.Error(w, "Couldn't save joined servers.", 500)
		return
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintln(w, "Successfully left server!")
}

func main() {
	err := os.MkdirAll("./db/chans/chantxt", 0755)
	if err != nil {
		log.Fatal(err)
	}

	err = os.MkdirAll("./db/chans/meta", 0755)
	if err != nil {
		log.Fatal(err)
	}

	http.HandleFunc("/send", getsendmsg)
	http.HandleFunc("/messages", sendmsg)
	http.HandleFunc("/display", displayCosmetics)
	http.HandleFunc("/ban", ban)
	http.HandleFunc("/mute", mute)
	http.HandleFunc("/display-pfp", displayPfp)
	http.HandleFunc("/changeUserthings", changeUserthings)
	http.HandleFunc("/login", login)
	http.HandleFunc("/isbanned", checkbanned)
	http.HandleFunc("/register", register)
	http.HandleFunc("/session", checkSession)
	http.HandleFunc("/getrank", getRank)
	http.HandleFunc("/chan/createnew", createChan)
	http.HandleFunc("/chan/newchannel/", addChansv)
	http.HandleFunc("/chan/newcategory/", addCategory)
	http.HandleFunc("/chan/list", listChansv)
	http.HandleFunc("/chan/servers", listServers)
	http.HandleFunc("/chan/owner", getServerOwner)
	http.HandleFunc("/chan/getchans", checkChan)
	http.HandleFunc("/chan/join/", joinChan)
	http.HandleFunc("/chan/leave/", leaveServer)

	fmt.Println("Talkify backend running on :8080")
	http.ListenAndServe(":8080", nil)
}
