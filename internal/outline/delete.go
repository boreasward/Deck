package outline

import (
	"crypto/sha256"
	"errors"
	"fmt"
)

func Delete(doc *Document, ids []int) ([]byte, error) {
	if err := editable(doc); err != nil {
		return nil, err
	}
	if sha256.Sum256(doc.Raw) != doc.Version {
		return nil, errors.New("日记版本已变更")
	}
	if len(ids) == 0 {
		return nil, errors.New("删除位置不能为空")
	}
	for _, id := range ids {
		if doc.Node(id) == nil {
			return nil, fmt.Errorf("当前小节没有列表项 %d", id)
		}
	}
	var changes []patch
	for _, id := range Targets(doc, ids, false) {
		node := doc.Node(id)
		changes = append(changes, patch{Span: Span{Start: node.Start, End: node.End}})
	}
	next, err := patchedDocument(doc, changes)
	if err != nil {
		return nil, err
	}
	return next.Raw, nil
}
