package main

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"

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

	fmt.Println("uploading thumbnail for video", videoID, "by user", userID)

	const maxMemory = 10 << 20 //bit shift 20 to the left (20MB)
	r.ParseMultipartForm(maxMemory)

	file, header, err := r.FormFile("thumbnail")
	mediaType := header.Header.Get("Content-Type")
	f, err := io.ReadAll(file)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error reading file to []byte: %v", err)
	}

	video, err := cfg.db.GetVideo(videoID)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error getting video: %v", err)
	}

	if video.UserID != userID {
		respondWithError(w, http.StatusUnauthorized, "user id doesn't match", err)
	}

	videoThumbnails[videoID] = thumbnail{
		data:      f,
		mediaType: mediaType,
	}

	// var url string = "http://localhost:" + cfg.port + "/api/thumbnails/" + videoIDString

	fileStr := base64.StdEncoding.EncodeToString(videoThumbnails[videoID].data)
	dataUrl := "data:" + videoThumbnails[videoID].mediaType + ";base64," + fileStr

	video.ThumbnailURL = &dataUrl

	cfg.db.UpdateVideo(video)

	respondWithJSON(w, http.StatusOK, video)
}
