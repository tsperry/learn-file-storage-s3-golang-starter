package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/auth"
	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/database"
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
		return
	}

	if video.UserID != userID {
		respondWithError(w, http.StatusUnauthorized, "user id doesn't match", err)
		return
	}

	// http.MaxBytesReader()

	r.ParseMultipartForm(maxMemory)
	file, header, err := r.FormFile("video")
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "unable to parse form request", err)
		return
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
		return
	}
	fmt.Printf("osFile.Name(): %v\n", osFile.Name())
	defer os.Remove(osFile.Name())
	defer osFile.Close()

	io.Copy(osFile, file)

	fastPath, err := processVideoForFastStart(osFile.Name())
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "ubale to convert to fast start", err)
		return
	}
	err = os.Rename(fastPath, osFile.Name())
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "unable to rename fast start file", err)
		return
	}

	osFile, err = os.Open(osFile.Name())
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "unable to open fast file path", err)
		return
	}

	aspectRatio, err := getVideoAspectRatio(osFile.Name())
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "ubale to get aspect ratio", err)
		return
	}

	prefix := "other"
	if aspectRatio == "16:9" {
		prefix = "landscape"
	} else if aspectRatio == "9:16" {
		prefix = "portrait"
	}

	_, err = osFile.Seek(0, io.SeekStart)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error resetting pointer for temp file", err)
		return
	}

	bucket := os.Getenv("S3_BUCKET")

	ext := strings.Split(mediaType, "/")[1]

	b := make([]byte, 32)
	_, err = rand.Read(b)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error generating rand byte", err)
		return
	}

	randIDString := base64.RawURLEncoding.EncodeToString(b)
	key := prefix + "/" + randIDString + "." + ext

	so := s3.PutObjectInput{
		Body:        osFile,
		ContentType: &mediaType,
		Bucket:      &bucket,
		Key:         &key,
	}

	s3PutOut, err := cfg.s3Client.PutObject(context.Background(), &so)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "error uploadedin to s3", err)
		return
	}
	fmt.Printf("s3PutOut.Size: %v\n", s3PutOut.Size)

	// videoURL := "http://" + os.Getenv("S3_BUCKET") + ".s3." + os.Getenv("S3_REGION") + ".amazonaws.com/" + key
	videoURL := bucket + "," + key
	fmt.Printf("videoURL: %v\n", videoURL)
	video.VideoURL = &videoURL

	err = cfg.db.UpdateVideo(video)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "couldn't update video", err)
		return
	}

	video, err = cfg.dbVideoToSignedVideo(video)
	if err != nil {
		respondWithError(w, http.StatusInternalServerError, "couldn't presign video url", err)
		return
	}

	respondWithJSON(w, http.StatusOK, video)

}

func getVideoAspectRatio(filePath string) (string, error) {
	fmt.Printf("filePath: %v\n", filePath)

	type VideoProbe struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
	}

	cmd := exec.Command("ffprobe", "-v", "error", "-print_format", "json", "-show_streams", filePath)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		fmt.Printf("run error: %v, stderr: %q\n", err, stderr.String())
		return "", err
	}

	out := stdout.Bytes()
	var videoDim VideoProbe
	if err := json.Unmarshal(out, &videoDim); err != nil {
		fmt.Printf("run error: %v", err)
		return "", err
	}

	ratio := float32(videoDim.Streams[0].Height) / float32(videoDim.Streams[0].Width)
	if ratio > 1.7 && ratio < 1.8 {
		return "9:16", nil
	} else if ratio > 0.5 && ratio < 0.6 {
		return "16:9", nil
	}
	return "other", nil
}

func processVideoForFastStart(filePath string) (string, error) {

	outPath := filePath + ".processing"

	cmd := exec.Command("ffmpeg", "-i", filePath, "-c", "copy", "-movflags", "faststart", "-f", "mp4", outPath)

	fmt.Printf("cmd: %v\n", cmd)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		fmt.Printf("run error: %v, stderr: %q\n", err, stderr.String())
		return "", err
	}
	return outPath, nil
}

func generatePresignedURL(s3Client *s3.Client, bucket, key string, expireTime time.Duration) (string, error) {

	psc := s3.NewPresignClient(s3Client)
	params := s3.GetObjectInput{
		Bucket: &bucket,
		Key:    &key,
	}
	psr, err := psc.PresignGetObject(context.Background(), &params, s3.WithPresignExpires(expireTime))
	if err != nil {
		fmt.Printf("run error: %v", err)
		return "", err
	}
	fmt.Printf("psr.URL: %v\n", psr.URL)
	return psr.URL, nil
}

func (cfg *apiConfig) dbVideoToSignedVideo(video database.Video) (database.Video, error) {

	if video.VideoURL == nil {
		return video, nil
	}

	videoUrl := *video.VideoURL

	video_url := strings.Split(videoUrl, ",")
	bucket := video_url[0]
	key := video_url[1]

	url, err := generatePresignedURL(cfg.s3Client, bucket, key, time.Duration(time.Minute*5))
	if err != nil {
		return video, err
	}
	video.VideoURL = &url
	return video, nil

}
