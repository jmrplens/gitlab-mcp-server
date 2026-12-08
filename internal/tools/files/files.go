// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package files

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hintVerifyFilePathRef is the 404 hint shared by repository file tools.
const hintVerifyFilePathRef = "verify file_path and ref exist with repository.tree"

// GetInput defines parameters for retrieving a file from a repository.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FilePath  string               `json:"file_path"  jsonschema:"Full path of the file in the repository, as written (e.g. src/main.go),required"`
	Ref       string               `json:"ref,omitempty" jsonschema:"Branch name, tag, or commit SHA,required"`
	StartLine int                  `json:"start_line,omitempty" jsonschema:"First line of the file to return, 1-based. Leave start_line and end_line out to read the whole file"`
	EndLine   int                  `json:"end_line,omitempty" jsonschema:"Last line of the file to return, inclusive. A value past the file's last line ends the range there"`
}

// Output represents a file retrieved from a repository.
//
// When the caller asked for a line range, Content holds those lines alone and
// StartLine, EndLine and TotalLines say which part of the file it is, while
// Size and SHA256 still describe the whole file, as GitLab sent them.
type Output struct {
	toolutil.HintableOutput
	FileName        string `json:"file_name"`
	FilePath        string `json:"file_path"`
	Size            int64  `json:"size"                  jsonschema:"Size in bytes of the whole file, also when content holds only a line range"`
	Encoding        string `json:"encoding"`
	Content         string `json:"content"`
	StartLine       int    `json:"start_line,omitempty"  jsonschema:"First line content holds, 1-based. Set only for a line range"`
	EndLine         int    `json:"end_line,omitempty"    jsonschema:"Last line content holds, inclusive. Set only for a line range"`
	TotalLines      int    `json:"total_lines,omitempty" jsonschema:"Number of lines of the whole file. Set only for a line range"`
	ContentCategory string `json:"content_category"`
	SHA256          string `json:"content_sha256"        jsonschema:"SHA-256 of the whole file, also when content holds only a line range"`
	Ref             string `json:"ref"`
	BlobID          string `json:"blob_id"`
	CommitID        string `json:"commit_id"`
	LastCommitID    string `json:"last_commit_id"`
	ExecuteFilemode bool   `json:"execute_filemode"`

	// ImageData holds raw image bytes for ImageContent responses (not serialized).
	ImageData []byte `json:"-"`
	// ImageMIMEType holds the MIME type for image files (not serialized).
	ImageMIMEType string `json:"-"`
}

// Get retrieves a single file from a GitLab repository by its path and the
// ref (branch, tag, or commit SHA) GitLab requires. If the file content is
// base64-encoded by the API, it is automatically decoded to plain text.
// Returns an error if the file is not found or decoding fails.
//
// start_line and end_line cut the decoded text to those lines after the read
// ([cutLines]), since GitLab's files API answers the whole file; a range no
// file can answer is refused before the request ([checkLineRange]).
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("fileGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	input.FilePath = toolutil.PlainPath(input.FilePath)
	if err := checkLineRange(input); err != nil {
		return Output{}, err
	}

	opts := &gl.GetFileOptions{}
	if input.Ref != "" {
		opts.Ref = new(input.Ref)
	}

	f, _, err := client.GL().RepositoryFiles.GetFile(string(input.ProjectID), input.FilePath, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("fileGet", err, "verify the file_path and ref exist; use repository.tree to browse files")
		}
		return Output{}, toolutil.WrapErrWithMessage("fileGet", err)
	}

	content := f.Content
	var imageData []byte
	imageMIME := toolutil.ImageMIMEType(f.FileName)
	category := contentCategory(imageMIME, toolutil.IsBinaryFile(f.FileName))

	if f.Encoding == "base64" {
		var decoded []byte
		decoded, err = base64.StdEncoding.DecodeString(f.Content)
		if err != nil {
			return Output{}, fmt.Errorf("fileGet: decode base64 content: %w", err)
		}
		content, imageData = splitContent(decoded, category)
	}

	var cut lineCut
	if input.wantsLineRange() {
		cut, err = cutLines(content, input.StartLine, input.EndLine)
		if err != nil {
			return Output{}, err
		}
		content = cut.content
	}

	return Output{
		FileName:        f.FileName,
		FilePath:        f.FilePath,
		Size:            f.Size,
		Encoding:        f.Encoding,
		Content:         content,
		StartLine:       cut.start,
		EndLine:         cut.end,
		TotalLines:      cut.total,
		ContentCategory: category,
		SHA256:          f.SHA256,
		Ref:             f.Ref,
		BlobID:          f.BlobID,
		CommitID:        f.CommitID,
		LastCommitID:    f.LastCommitID,
		ExecuteFilemode: f.ExecuteFilemode,
		ImageData:       imageData,
		ImageMIMEType:   imageMIME,
	}, nil
}

// ---------------------------------------------------------------------------
// CreateFile
// ---------------------------------------------------------------------------.

// CreateInput defines parameters for creating a new file in a repository.
type CreateInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	FilePath        string               `json:"file_path"               jsonschema:"Full path of the new file in the repository, as written (e.g. src/main.go),required"`
	Branch          string               `json:"branch"                  jsonschema:"Branch to create the file on,required"`
	Content         string               `json:"content"                 jsonschema:"File content,required"`
	CommitMessage   string               `json:"commit_message"          jsonschema:"Commit message,required"`
	StartBranch     string               `json:"start_branch,omitempty"  jsonschema:"Branch to start from (creates new branch if different from branch)"`
	Encoding        string               `json:"encoding,omitempty"      jsonschema:"Content encoding: text or base64 (default: text)"`
	AuthorEmail     string               `json:"author_email,omitempty"  jsonschema:"Commit author email"`
	AuthorName      string               `json:"author_name,omitempty"   jsonschema:"Commit author name"`
	ExecuteFilemode *bool                `json:"execute_filemode,omitempty" jsonschema:"Enable execute permission on the file"`
}

// FileInfoOutput represents the result of a file create or update operation.
type FileInfoOutput struct {
	toolutil.HintableOutput
	FilePath     string `json:"file_path"`
	Branch       string `json:"branch"`
	CommitID     string `json:"commit_id,omitempty"`
	LastCommitID string `json:"last_commit_id,omitempty"`
}

// Create creates a new file in a GitLab repository.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (FileInfoOutput, error) {
	if err := ctx.Err(); err != nil {
		return FileInfoOutput{}, err
	}
	if input.ProjectID == "" {
		return FileInfoOutput{}, errors.New("fileCreate: project_id is required")
	}
	// The file path is the last segment of the endpoint, so an empty one sends
	// GitLab a POST to /projects/:id/repository/files/ and asks it to create a
	// file with no name, which it refuses. An encoded one is decoded first:
	// GitLab takes the segment as the file's name, so "src%2Fmain.go" passed
	// through would commit a file literally named that at the root.
	input.FilePath = toolutil.PlainPath(input.FilePath)
	if input.FilePath == "" {
		return FileInfoOutput{}, errors.New("fileCreate: file_path is required")
	}
	if input.Branch == "" {
		return FileInfoOutput{}, errors.New("fileCreate: branch is required")
	}
	if input.CommitMessage == "" {
		return FileInfoOutput{}, errors.New("fileCreate: commit_message is required")
	}
	opts := &gl.CreateFileOptions{
		Branch:        new(input.Branch),
		Content:       new(input.Content),
		CommitMessage: new(input.CommitMessage),
	}
	if input.StartBranch != "" {
		opts.StartBranch = new(input.StartBranch)
	}
	if input.Encoding != "" {
		opts.Encoding = new(input.Encoding)
	}
	if input.AuthorEmail != "" {
		opts.AuthorEmail = new(input.AuthorEmail)
	}
	if input.AuthorName != "" {
		opts.AuthorName = new(input.AuthorName)
	}
	if input.ExecuteFilemode != nil {
		opts.ExecuteFilemode = input.ExecuteFilemode
	}
	info, _, err := client.GL().RepositoryFiles.CreateFile(string(input.ProjectID), input.FilePath, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return FileInfoOutput{}, toolutil.WrapErrWithHint("fileCreate", err, "the file may already exist. Use repository.file_update to modify an existing file, or verify the branch name")
		}
		return FileInfoOutput{}, toolutil.WrapErrWithMessage("fileCreate", err)
	}
	return enrichFileInfoOutput(ctx, client, string(input.ProjectID), info.FilePath, info.Branch), nil
}

// ---------------------------------------------------------------------------
// UpdateFile
// ---------------------------------------------------------------------------.

// UpdateInput defines parameters for updating an existing file in a repository.
type UpdateInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	FilePath        string               `json:"file_path"               jsonschema:"Full path of the file to update, as written (e.g. src/main.go),required"`
	Branch          string               `json:"branch"                  jsonschema:"Branch to update the file on,required"`
	Content         string               `json:"content"                 jsonschema:"New file content,required"`
	CommitMessage   string               `json:"commit_message"          jsonschema:"Commit message,required"`
	StartBranch     string               `json:"start_branch,omitempty"  jsonschema:"Branch to start from"`
	Encoding        string               `json:"encoding,omitempty"      jsonschema:"Content encoding: text or base64 (default: text)"`
	AuthorEmail     string               `json:"author_email,omitempty"  jsonschema:"Commit author email"`
	AuthorName      string               `json:"author_name,omitempty"   jsonschema:"Commit author name"`
	LastCommitID    string               `json:"last_commit_id,omitempty" jsonschema:"Last known commit ID for optimistic locking"`
	ExecuteFilemode *bool                `json:"execute_filemode,omitempty" jsonschema:"Enable execute permission on the file"`
}

// Update updates an existing file in a GitLab repository.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (FileInfoOutput, error) {
	if err := ctx.Err(); err != nil {
		return FileInfoOutput{}, err
	}
	if input.ProjectID == "" {
		return FileInfoOutput{}, errors.New("fileUpdate: project_id is required")
	}
	input.FilePath = toolutil.PlainPath(input.FilePath)
	if input.Branch == "" {
		return FileInfoOutput{}, errors.New("fileUpdate: branch is required")
	}
	if input.CommitMessage == "" {
		return FileInfoOutput{}, errors.New("fileUpdate: commit_message is required")
	}
	opts := &gl.UpdateFileOptions{
		Branch:        new(input.Branch),
		Content:       new(input.Content),
		CommitMessage: new(input.CommitMessage),
	}
	if input.StartBranch != "" {
		opts.StartBranch = new(input.StartBranch)
	}
	if input.Encoding != "" {
		opts.Encoding = new(input.Encoding)
	}
	if input.AuthorEmail != "" {
		opts.AuthorEmail = new(input.AuthorEmail)
	}
	if input.AuthorName != "" {
		opts.AuthorName = new(input.AuthorName)
	}
	if input.LastCommitID != "" {
		opts.LastCommitID = new(input.LastCommitID)
	}
	if input.ExecuteFilemode != nil {
		opts.ExecuteFilemode = input.ExecuteFilemode
	}
	info, _, err := client.GL().RepositoryFiles.UpdateFile(string(input.ProjectID), input.FilePath, opts, gl.WithContext(ctx))
	if err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return FileInfoOutput{}, toolutil.WrapErrWithHint("fileUpdate", err, "verify the file exists and encoding is 'text' or 'base64'; check that the branch name is correct")
		case toolutil.IsHTTPStatus(err, http.StatusConflict):
			return FileInfoOutput{}, toolutil.WrapErrWithHint("fileUpdate", err, "the file was modified since last_commit_id. Re-read the file to get the current last_commit_id and retry")
		default:
			return FileInfoOutput{}, toolutil.WrapErrWithMessage("fileUpdate", err)
		}
	}
	return enrichFileInfoOutput(ctx, client, string(input.ProjectID), info.FilePath, info.Branch), nil
}

// enrichFileInfoOutput adds commit metadata when GitLab exposes it for the file.
func enrichFileInfoOutput(ctx context.Context, client *gitlabclient.Client, projectID, filePath, branch string) FileInfoOutput {
	output := FileInfoOutput{FilePath: filePath, Branch: branch}
	if client == nil || projectID == "" || filePath == "" || branch == "" {
		return output
	}
	//gitlab:request optional: commit metadata enriches an answer the write already produced, and a failed read is ignored
	metadata, _, err := client.GL().RepositoryFiles.GetFileMetaData(projectID, filePath, &gl.GetFileMetaDataOptions{Ref: new(branch)}, gl.WithContext(ctx))
	if err != nil {
		return output
	}
	output.CommitID = metadata.CommitID
	output.LastCommitID = metadata.LastCommitID
	return output
}

// ---------------------------------------------------------------------------
// DeleteFile
// ---------------------------------------------------------------------------.

// DeleteInput defines parameters for deleting a file from a repository.
type DeleteInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	FilePath      string               `json:"file_path"               jsonschema:"Full path of the file to delete, as written (e.g. src/main.go),required"`
	Branch        string               `json:"branch"                  jsonschema:"Branch to delete the file from,required"`
	CommitMessage string               `json:"commit_message"          jsonschema:"Commit message,required"`
	StartBranch   string               `json:"start_branch,omitempty"  jsonschema:"Branch to start from"`
	AuthorEmail   string               `json:"author_email,omitempty"  jsonschema:"Commit author email"`
	AuthorName    string               `json:"author_name,omitempty"   jsonschema:"Commit author name"`
	LastCommitID  string               `json:"last_commit_id,omitempty" jsonschema:"Last known commit ID for optimistic locking"`
}

// Delete deletes a file from a GitLab repository.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("fileDelete: project_id is required")
	}
	input.FilePath = toolutil.PlainPath(input.FilePath)
	if input.Branch == "" {
		return errors.New("fileDelete: branch is required")
	}
	if input.CommitMessage == "" {
		return errors.New("fileDelete: commit_message is required")
	}
	opts := &gl.DeleteFileOptions{
		Branch:        new(input.Branch),
		CommitMessage: new(input.CommitMessage),
	}
	if input.StartBranch != "" {
		opts.StartBranch = new(input.StartBranch)
	}
	if input.AuthorEmail != "" {
		opts.AuthorEmail = new(input.AuthorEmail)
	}
	if input.AuthorName != "" {
		opts.AuthorName = new(input.AuthorName)
	}
	if input.LastCommitID != "" {
		opts.LastCommitID = new(input.LastCommitID)
	}
	_, err := client.GL().RepositoryFiles.DeleteFile(string(input.ProjectID), input.FilePath, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return toolutil.WrapErrWithHint("fileDelete", err, "the file does not exist at the specified path or branch. Verify with repository.file_get first")
		}
		return toolutil.WrapErrWithMessage("fileDelete", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// GetFileBlame
// ---------------------------------------------------------------------------.

// BlameInput defines parameters for retrieving file blame information.
type BlameInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"            jsonschema:"Project ID or URL-encoded path,required"`
	FilePath   string               `json:"file_path"             jsonschema:"Full path of the file in the repository, as written (e.g. src/main.go),required"`
	Ref        string               `json:"ref,omitempty"         jsonschema:"Branch, tag, or commit SHA,required"`
	RangeStart int                  `json:"range_start,omitempty" jsonschema:"Start line number for blame range"`
	RangeEnd   int                  `json:"range_end,omitempty"   jsonschema:"End line number for blame range"`
}

// BlameRangeCommitOutput represents the commit info for a blame range.
type BlameRangeCommitOutput struct {
	ID            string `json:"id"`
	Message       string `json:"message"`
	AuthorName    string `json:"author_name"`
	AuthorEmail   string `json:"author_email"`
	AuthoredDate  string `json:"authored_date,omitempty"`
	CommittedDate string `json:"committed_date,omitempty"`
}

// BlameRangeOutput represents one blame range with commit and lines.
type BlameRangeOutput struct {
	Commit BlameRangeCommitOutput `json:"commit"`
	Lines  []string               `json:"lines"`
}

// BlameOutput holds blame information for a file.
type BlameOutput struct {
	toolutil.HintableOutput
	FilePath string             `json:"file_path"`
	Ranges   []BlameRangeOutput `json:"ranges"`
}

// Blame retrieves blame information for a file in a GitLab repository.
func Blame(ctx context.Context, client *gitlabclient.Client, input BlameInput) (BlameOutput, error) {
	if err := ctx.Err(); err != nil {
		return BlameOutput{}, err
	}
	if input.ProjectID == "" {
		return BlameOutput{}, errors.New("fileBlame: project_id is required")
	}
	input.FilePath = toolutil.PlainPath(input.FilePath)
	opts := &gl.GetFileBlameOptions{}
	if input.Ref != "" {
		opts.Ref = new(input.Ref)
	}
	if input.RangeStart > 0 {
		opts.RangeStart = new(int64(input.RangeStart))
	}
	if input.RangeEnd > 0 {
		opts.RangeEnd = new(int64(input.RangeEnd))
	}
	ranges, _, err := client.GL().RepositoryFiles.GetFileBlame(string(input.ProjectID), input.FilePath, opts, gl.WithContext(ctx))
	if err != nil {
		return BlameOutput{}, toolutil.WrapErrWithStatusHint("fileBlame", err, http.StatusNotFound,
			"verify file_path and ref exist with repository.tree; range_start/range_end must be 1-based and within the file's line count")
	}
	out := make([]BlameRangeOutput, len(ranges))
	for i, r := range ranges {
		c := BlameRangeCommitOutput{
			ID:          r.Commit.ID,
			Message:     r.Commit.Message,
			AuthorName:  r.Commit.AuthorName,
			AuthorEmail: r.Commit.AuthorEmail,
		}
		if r.Commit.AuthoredDate != nil {
			c.AuthoredDate = r.Commit.AuthoredDate.Format(time.RFC3339)
		}
		if r.Commit.CommittedDate != nil {
			c.CommittedDate = r.Commit.CommittedDate.Format(time.RFC3339)
		}
		out[i] = BlameRangeOutput{Commit: c, Lines: r.Lines}
	}
	return BlameOutput{FilePath: input.FilePath, Ranges: out}, nil
}

// The content categories a read files a file under.
const (
	categoryText   = "text"
	categoryImage  = "image"
	categoryBinary = "binary"
)

// contentCategory names what a file holds: an image when its name carries an
// image type, a binary when its extension is one, and text otherwise. Early
// returns rather than a tagless switch, so the mutation tool, which cannot
// see a case expression, measures each condition.
func contentCategory(imageMIME string, isBinary bool) string {
	if imageMIME != "" {
		return categoryImage
	}
	if isBinary {
		return categoryBinary
	}
	return categoryText
}

// splitContent puts a file's bytes where its category says: an image's into
// the image data, a binary's nowhere, and a text's into the content.
func splitContent(data []byte, category string) (content string, imageData []byte) {
	if category == categoryImage {
		return "", data
	}
	if category == categoryBinary {
		return "", nil
	}
	return string(data), nil
}

// extToLang maps file extensions to code fence language hints.
var extToLang = map[string]string{
	".go":         "go",
	".py":         "python",
	".js":         "javascript",
	".ts":         "typescript",
	".rb":         "ruby",
	".rs":         "rust",
	".java":       "java",
	".kt":         "kotlin",
	".kts":        "kotlin",
	".cs":         "csharp",
	".cpp":        "cpp",
	".cc":         "cpp",
	".cxx":        "cpp",
	".hpp":        "cpp",
	".c":          "c",
	".h":          "c",
	".swift":      "swift",
	".sh":         "bash",
	".bash":       "bash",
	".ps1":        "powershell",
	".psm1":       "powershell",
	".yaml":       "yaml",
	".yml":        "yaml",
	".json":       "json",
	".xml":        "xml",
	".html":       "html",
	".htm":        "html",
	".css":        "css",
	".scss":       "scss",
	".sql":        "sql",
	".md":         "markdown",
	".markdown":   "markdown",
	".dockerfile": "dockerfile",
	".toml":       "toml",
	".ini":        "ini",
	".cfg":        "ini",
	".r":          "r",
	".lua":        "lua",
	".pl":         "perl",
	".pm":         "perl",
	".php":        "php",
	".proto":      "protobuf",
	".tf":         "hcl",
	".graphql":    "graphql",
	".gql":        "graphql",
}

// langFromPath returns a code fence language hint based on the file extension.
func langFromPath(filePath string) string {
	return extToLang[strings.ToLower(path.Ext(filePath))]
}

// ---------------------------------------------------------------------------
// GetFileMetaData
// ---------------------------------------------------------------------------.

// MetaDataInput defines parameters for retrieving file metadata (no content).
type MetaDataInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FilePath  string               `json:"file_path"  jsonschema:"Full path of the file in the repository, as written (e.g. src/main.go),required"`
	Ref       string               `json:"ref,omitempty" jsonschema:"Branch, tag, or commit SHA,required"`
}

// MetaDataOutput holds file metadata. The metadata endpoints use HEAD
// requests, so Content mirrors gl.File.Content but is normally empty; it is
// surfaced for 1:1 parity with the GitLab File representation.
type MetaDataOutput struct {
	toolutil.HintableOutput
	FileName        string `json:"file_name"`
	FilePath        string `json:"file_path"`
	Size            int64  `json:"size"`
	Encoding        string `json:"encoding"`
	Content         string `json:"content,omitempty"`
	Ref             string `json:"ref"`
	BlobID          string `json:"blob_id"`
	CommitID        string `json:"commit_id"`
	LastCommitID    string `json:"last_commit_id"`
	ExecuteFilemode bool   `json:"execute_filemode"`
	SHA256          string `json:"content_sha256"`
}

// GetMetaData retrieves file metadata without content from a GitLab repository.
func GetMetaData(ctx context.Context, client *gitlabclient.Client, input MetaDataInput) (MetaDataOutput, error) {
	return getFileMetadata(ctx, input.ProjectID, input.FilePath, input.Ref, "fileGetMetaData", "fileGetMetaData: project_id is required",
		func(projectID, filePath, ref string) (*gl.File, error) {
			opts := &gl.GetFileMetaDataOptions{}
			if ref != "" {
				opts.Ref = new(ref)
			}
			file, _, err := client.GL().RepositoryFiles.GetFileMetaData(projectID, filePath, opts, gl.WithContext(ctx))
			return file, err
		})
}

func getFileMetadata(ctx context.Context, projectID toolutil.StringOrInt, filePath, ref, operation, missingProjectMsg string, get func(string, string, string) (*gl.File, error)) (MetaDataOutput, error) {
	if err := ctx.Err(); err != nil {
		return MetaDataOutput{}, err
	}
	if projectID == "" {
		return MetaDataOutput{}, errors.New(missingProjectMsg)
	}
	file, err := get(string(projectID), toolutil.PlainPath(filePath), ref)
	if err != nil {
		return MetaDataOutput{}, toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, hintVerifyFilePathRef)
	}
	return fileMetadataOutput(file), nil
}

func fileMetadataOutput(file *gl.File) MetaDataOutput {
	return MetaDataOutput{
		FileName:        file.FileName,
		FilePath:        file.FilePath,
		Size:            file.Size,
		Encoding:        file.Encoding,
		Content:         file.Content,
		Ref:             file.Ref,
		BlobID:          file.BlobID,
		CommitID:        file.CommitID,
		LastCommitID:    file.LastCommitID,
		ExecuteFilemode: file.ExecuteFilemode,
		SHA256:          file.SHA256,
	}
}

// ---------------------------------------------------------------------------
// GetRawFile
// ---------------------------------------------------------------------------.

// RawInput defines parameters for retrieving raw file content.
type RawInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FilePath  string               `json:"file_path"  jsonschema:"Full path of the file in the repository, as written (e.g. src/main.go),required"`
	Ref       string               `json:"ref,omitempty" jsonschema:"Branch, tag, or commit SHA (defaults to default branch)"`
	LFS       *bool                `json:"lfs,omitempty" jsonschema:"Fetch the target of an LFS pointer instead of the pointer file itself"`
}

// RawOutput holds the raw content of a file.
type RawOutput struct {
	toolutil.HintableOutput
	FilePath        string `json:"file_path"`
	Size            int    `json:"size"`
	Content         string `json:"content"`
	ContentCategory string `json:"content_category"`

	// ImageData holds raw image bytes for ImageContent responses (not serialized).
	ImageData []byte `json:"-"`
	// ImageMIMEType holds the MIME type for image files (not serialized).
	ImageMIMEType string `json:"-"`
}

// GetRaw retrieves the raw content of a file from a GitLab repository.
func GetRaw(ctx context.Context, client *gitlabclient.Client, input RawInput) (RawOutput, error) {
	if err := ctx.Err(); err != nil {
		return RawOutput{}, err
	}
	if input.ProjectID == "" {
		return RawOutput{}, errors.New("fileGetRaw: project_id is required")
	}
	input.FilePath = toolutil.PlainPath(input.FilePath)
	opts := &gl.GetRawFileOptions{}
	if input.Ref != "" {
		opts.Ref = new(input.Ref)
	}
	if input.LFS != nil {
		opts.LFS = input.LFS
	}
	// Streamed via GetRawFileReader (client-go v2.58.0) so the configured
	// file-size cap is enforced without buffering an arbitrarily large blob:
	// reading stops one byte past the limit instead of downloading the rest.
	reader, _, err := client.GL().RepositoryFiles.GetRawFileReader(string(input.ProjectID), input.FilePath, opts, gl.WithContext(ctx))
	if err != nil {
		return RawOutput{}, toolutil.WrapErrWithStatusHint("fileGetRaw", err, http.StatusNotFound,
			hintVerifyFilePathRef)
	}
	defer reader.Close()

	maxSize := toolutil.GetUploadConfig().MaxFileSize
	data, err := io.ReadAll(io.LimitReader(reader, maxSize+1))
	if err != nil {
		return RawOutput{}, toolutil.WrapErr("fileGetRaw", err)
	}
	if int64(len(data)) > maxSize {
		return RawOutput{}, fmt.Errorf("fileGetRaw: %s exceeds the configured file size limit (%d bytes); raise GITLAB_MCP_UPLOAD_MAX_FILE_SIZE to fetch it", input.FilePath, maxSize)
	}

	imageMIME := toolutil.ImageMIMEType(input.FilePath)
	category := contentCategory(imageMIME, toolutil.IsBinaryFile(input.FilePath))
	content, imageData := splitContent(data, category)

	return RawOutput{
		FilePath:        input.FilePath,
		Size:            len(data),
		Content:         content,
		ContentCategory: category,
		ImageData:       imageData,
		ImageMIMEType:   imageMIME,
	}, nil
}

// ---------------------------------------------------------------------------
// GetRawFileMetaData
// ---------------------------------------------------------------------------.

// RawMetaDataInput defines parameters for retrieving raw file metadata via HEAD request.
type RawMetaDataInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FilePath  string               `json:"file_path"  jsonschema:"Full path of the file in the repository, as written (e.g. src/main.go),required"`
	Ref       string               `json:"ref,omitempty" jsonschema:"Branch, tag, or commit SHA (defaults to default branch)"`
	LFS       *bool                `json:"lfs,omitempty" jsonschema:"Fetch the target of an LFS pointer instead of the pointer file itself"`
}

// GetRawFileMetaData retrieves file metadata from the raw file endpoint
// (HEAD request). Returns the same metadata as GetFileMetaData but uses
// a different API endpoint. Useful for checking file existence efficiently.
func GetRawFileMetaData(ctx context.Context, client *gitlabclient.Client, input RawMetaDataInput) (MetaDataOutput, error) {
	return getFileMetadata(ctx, input.ProjectID, input.FilePath, input.Ref, "fileGetRawMetaData", "fileGetRawMetaData: project_id is required. Use project.list to find the ID first, then pass it as project_id",
		func(projectID, filePath, ref string) (*gl.File, error) {
			opts := &gl.GetRawFileOptions{}
			if ref != "" {
				opts.Ref = new(ref)
			}
			if input.LFS != nil {
				opts.LFS = input.LFS
			}
			file, _, err := client.GL().RepositoryFiles.GetRawFileMetaData(projectID, filePath, opts, gl.WithContext(ctx))
			return file, err
		})
}
