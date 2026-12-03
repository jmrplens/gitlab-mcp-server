// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go contains unit tests for model registry Markdown
// formatting functions.
package modelregistry

import (
	"testing"
)

// TestFormatDownloadMarkdown validates Markdown rendering of a downloaded
// ML model package file.
//
// Each case pins the whole response rather than a substring: the card's rows,
// the note and the guidance section are one document, and a substring
// assertion is what let a row survive in a table another row had already
// closed. The cases cover a populated download, a response with nothing in it
// but a size, and a large file.
func TestFormatDownloadMarkdown(t *testing.T) {
	tests := []struct {
		name  string
		input DownloadOutput
		want  string
	}{
		{
			name: "all fields populated",
			input: DownloadOutput{
				ProjectID:      "42",
				ModelVersionID: "7",
				Path:           "models/v1",
				Filename:       "classifier.bin",
				ContentBase64:  "bW9kZWwtZGF0YQ==",
				SizeBytes:      1024,
			},
			want: "## ML Model Package: classifier.bin\n\n" +
				"- **Project**: 42\n" +
				"- **Model Version**: 7\n" +
				"- **Path**: models/v1\n" +
				"- **Filename**: classifier.bin\n" +
				"- **Size**: 1024 bytes\n\n" +
				"_Content is base64-encoded in the structured JSON output._\n\n" +
				"---\n💡 **Next steps:**\n" +
				"- Use `package.list` to browse available model packages\n",
		},
		{
			name: "empty fields render the resource heading and the size alone",
			input: DownloadOutput{
				ProjectID:      "",
				ModelVersionID: "",
				Path:           "",
				Filename:       "",
				SizeBytes:      0,
			},
			want: "## ML Model Package\n\n" +
				"- **Size**: 0 bytes\n\n" +
				"_Content is base64-encoded in the structured JSON output._\n\n" +
				"---\n💡 **Next steps:**\n" +
				"- Use `package.list` to browse available model packages\n",
		},
		{
			name: "large file size renders correctly",
			input: DownloadOutput{
				ProjectID:      "group/project",
				ModelVersionID: "candidate:5",
				Path:           "deep/nested/path",
				Filename:       "weights.h5",
				SizeBytes:      104857600,
			},
			want: "## ML Model Package: weights.h5\n\n" +
				"- **Project**: group/project\n" +
				"- **Model Version**: candidate:5\n" +
				"- **Path**: deep/nested/path\n" +
				"- **Filename**: weights.h5\n" +
				"- **Size**: 104857600 bytes\n\n" +
				"_Content is base64-encoded in the structured JSON output._\n\n" +
				"---\n💡 **Next steps:**\n" +
				"- Use `package.list` to browse available model packages\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatDownloadMarkdown(tt.input); got != tt.want {
				t.Errorf("FormatDownloadMarkdown() =\n%q\nwant:\n%q", got, tt.want)
			}
		})
	}
}

// TestFormatMLflowArtifactDownloadMarkdown validates the card of a file
// downloaded through the MLflow artifacts API, pinning the whole response: a
// populated download, and one with nothing but a size, whose heading names
// the resource alone.
func TestFormatMLflowArtifactDownloadMarkdown(t *testing.T) {
	const tail = "_Content is base64-encoded in the structured JSON output._\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Use `model_registry.download` to download a file of the model version's package by its directory and file name\n"
	tests := []struct {
		name  string
		input MLflowArtifactDownloadOutput
		want  string
	}{
		{
			name: "all fields populated",
			input: MLflowArtifactDownloadOutput{
				ProjectID: "group/project", ModelVersion: "candidate:5", FilePath: "model/model.pkl",
				ContentBase64: "bW9kZWw=", SizeBytes: 5,
			},
			want: "## MLflow Artifact: model/model.pkl\n\n" +
				"- **Project**: group/project\n" +
				"- **Model Version**: candidate:5\n" +
				"- **File Path**: model/model.pkl\n" +
				"- **Size**: 5 bytes\n\n" + tail,
		},
		{
			name:  "empty fields render the resource heading and the size alone",
			input: MLflowArtifactDownloadOutput{},
			want:  "## MLflow Artifact\n\n- **Size**: 0 bytes\n\n" + tail,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatMLflowArtifactDownloadMarkdown(tt.input); got != tt.want {
				t.Errorf("FormatMLflowArtifactDownloadMarkdown() =\n%q\nwant:\n%q", got, tt.want)
			}
		})
	}
}
