package cloud115

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestGetExportDirectoryTreeStatusDecoding(t *testing.T) {
	cases := []struct {
		name string
		body string
		want ExportDirStatusResponse
	}{
		{"对象且数字状态", `{"state":true,"errno":0,"data":{"export_id":"e1","pick_code":"p","status":1,"file_name":"a.txt","progress":40,"file_id":"f"}}`,
			ExportDirStatusResponse{State: true, Data: []ExportDirStatusData{{ExportID: "e1", PickCode: "p", Status: 1, FileName: "a.txt", Progress: 40, FileID: "f"}}}},
		{"数组且布尔状态", `{"state":true,"data":[{"export_id":"e1","status":true},{"export_id":"e2","status":false},"bad"]}`,
			ExportDirStatusResponse{State: true, Data: []ExportDirStatusData{{ExportID: "e1", Status: 2}, {ExportID: "e2", Status: 0}}}},
		{"缺少状态但已完成", `{"state":true,"data":{"pick_code":"p"}}`,
			ExportDirStatusResponse{State: true, Data: []ExportDirStatusData{{PickCode: "p", Status: 2}}}},
		{"缺少状态且未完成", `{"state":false,"error":"x","errNo":7,"code":3,"message":"m","data":{"pick_code":"p"}}`,
			ExportDirStatusResponse{Error: "x", ErrNo: 7, Code: 3, Message: "m", Data: []ExportDirStatusData{{PickCode: "p"}}}},
		{"无数据", `{"state":true,"data":[]}`, ExportDirStatusResponse{State: true}},
		{"数据为其他类型", `{"state":true,"data":"pending"}`, ExportDirStatusResponse{State: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			client := &Client{httpClient: &http.Client{Transport: logPrivacyRoundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
			got, err := client.GetExportDirectoryTreeStatus("e1", "")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(*got, tc.want) {
				t.Fatalf("got %+v\nwant %+v", *got, tc.want)
			}
		})
	}
}
