package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/auth"
	"github.com/google/uuid"
)

func (cfg *apiConfig) handlerUploadVideo(w http.ResponseWriter, r *http.Request) {

	const maxMemory = 1 << 30 // 1GB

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

	// http.MaxBytesReader()

	r.ParseMultipartForm(maxMemory)
	file, header, err := r.FormFile("video")
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "unable to parse form request", err)
	}
	defer file.Close()

	mediaType, _, err := mime.ParseMediaType(header.Header.Get("Content-Type"))
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error getting mime type", err)
		return
	}
	if !slices.Contains([]string{"video/mp4"}, mediaType) {
		respondWithError(w, http.StatusBadRequest, "only 'image/jpeg' and 'image/png' are supported", nil)
		return
	}

	osFile, err := os.CreateTemp("", "tubely-upload.mp4")
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "unable to save local copy", err)
	}
	fmt.Printf("osFile.Name(): %v\n", osFile.Name())
	defer os.Remove(osFile.Name())
	defer osFile.Close()

	io.Copy(osFile, file)

	_, err = osFile.Seek(0, io.SeekStart)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error resetting pointer for temp file", err)
	}

	bucket := os.Getenv("S3_BUCKET")

	ext := strings.Split(mediaType, "/")[1]

	b := make([]byte, 32)
	_, err = rand.Read(b)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error generating rand byte", err)
	}

	randIDString := base64.RawURLEncoding.EncodeToString(b)
	key := randIDString + "." + ext

	so := s3.PutObjectInput{
		Body:        osFile,
		ContentType: &mediaType,
		Bucket:      &bucket,
		Key:         &key,
	}

	fmt.Printf("so.Body: %v\n", so.Body)
	fmt.Printf("so.ContentType: %v\n", *so.ContentType)
	fmt.Printf("so.Bucket: %v\n", *so.Bucket)
	fmt.Printf("so.Key: %v\n", *so.Key)

	cfg.s3Client.PutObject(context.Background(), &so)

	videoURL := "http://" + os.Getenv("S3_BUCKET") + ".s3." + os.Getenv("S3_REGION") + ".amazonaws.com/" + key
	fmt.Printf("videoURL: %v\n", videoURL)
	video.VideoURL = &videoURL

	err = cfg.db.UpdateVideo(video)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "couldn't update video", err)
	}

	respondWithJSON(w, http.StatusOK, video)

}
