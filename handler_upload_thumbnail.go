package main

import (
	"crypto/rand"
	"encoding/base64"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/auth"
	"github.com/google/uuid"
)

func (cfg *apiConfig) handlerUploadThumbnail(w http.ResponseWriter, r *http.Request) {
	videoIDString := r.PathValue("videoID")
	videoID, err := uuid.Parse(videoIDString)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid ID", err)
		return
	}

	token, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithError(w, http.StatusUnauthorized, "Couldn't find JWT", err)
		return
	}

	userID, err := auth.ValidateJWT(token, cfg.jwtSecret)
	if err != nil {
		respondWithError(w, http.StatusUnauthorized, "Couldn't validate JWT", err)
		return
	}

	video, err := cfg.db.GetVideo(videoID)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error getting video: %v", err)
	}

	if video.UserID != userID {
		respondWithError(w, http.StatusUnauthorized, "user id doesn't match", err)
	}

	const maxMemory = 10 << 20 //bit shift 20 to the left (20MB)
	r.ParseMultipartForm(maxMemory)

	file, header, err := r.FormFile("thumbnail")
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "unable to parse form request", err)
	}
	defer file.Close()

	mediaType, _, err := mime.ParseMediaType(header.Header.Get("Content-Type"))
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error getting mime type", err)
		return
	}
	if !slices.Contains([]string{"image/jpeg", "image/png"}, mediaType) {
		respondWithError(w, http.StatusBadRequest, "only 'image/jpeg' and 'image/png' are supported", nil)
		return
	}

	// _, err := io.ReadAll(file)
	// if err != nil {
	// 	respondWithError(w, http.StatusInternalServerError, "error reading file to []byte: %v", err)
	// }

	ext := strings.Split(mediaType, "/")[1]

	b := make([]byte, 32)
	_, err = rand.Read(b)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error generating rand byte", err)
	}

	randIDString := base64.RawURLEncoding.EncodeToString(b)

	assetDiskPath := filepath.Join(cfg.assetsRoot, randIDString+"."+ext)

	dst, err := os.Create(assetDiskPath)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "unable to create file", err)
	}
	defer dst.Close()

	// _, err = osPath.Write(f)
	// if err != nil {
	// 	respondWithError(w, http.StatusInternalServerError, "unable to write file to path", err)
	// }

	_, err = io.Copy(dst, file)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "unable to wirte file", err)
	}

	// fileStr := base64.StdEncoding.EncodeToString(videoThumbnails[videoID].data)
	// dataUrl := "data:" + videoThumbnails[videoID].mediaType + ";base64," + fileStr

	assetURL := "http://localhost:" + cfg.port + "/" + assetDiskPath

	video.ThumbnailURL = &assetURL

	err = cfg.db.UpdateVideo(video)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "couldn't update video", err)
	}

	respondWithJSON(w, http.StatusOK, video)
}
