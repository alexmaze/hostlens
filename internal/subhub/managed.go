package subhub

import (
	"errors"
	"maps"
	"strings"
	"time"
)

// Record intent before dispatch. Only an operation initiated by this Hub may
// publish an Agent's client credential to the user's device subscriptions.
type ManagedTask struct {
	ID, Action, Name, User, IP string
	Publish                    bool
	Started                    int64
}

func (s *Service) ManagedTasks() map[string]ManagedTask {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.data.Tasks)
}
func (s *Service) BeginManaged(nodeID string, t ManagedTask) (ManagedTask, error) {
	t.ID = token(18)
	t.Started = time.Now().Unix()
	err := s.change(func(st *state) error {
		if st.Tasks == nil {
			st.Tasks = map[string]ManagedTask{}
		}
		if _, ok := st.Tasks[nodeID]; ok {
			return errors.New("服务器已有任务或订阅待同步")
		}
		for _, v := range st.Sources {
			if v.Managed && v.NodeID == nodeID {
				if !v.Removed && t.Action == "install" {
					return errors.New("已有托管来源，需要先处理原实例")
				}
				continue
			}
			if t.Name != "" && v.Name == t.Name {
				return errors.New("来源名称已存在")
			}
		}
		for _, pending := range st.Tasks {
			if t.Name != "" && pending.Name == t.Name {
				return errors.New("其他任务已使用这个名称")
			}
		}
		st.Tasks[nodeID] = t
		return nil
	})
	return t, err
}

func (s *Service) FinishManaged(nodeID, taskID, instance, name, link string, success bool) error {
	return s.change(func(st *state) error {
		t, ok := st.Tasks[nodeID]
		if !ok || t.ID != taskID {
			return ErrMissing
		}
		delete(st.Tasks, nodeID)
		if !success {
			return nil
		}
		var src *source
		for i, v := range st.Sources {
			if v.Managed && v.NodeID == nodeID {
				src = &st.Sources[i]
			} else if v.Name == name && name != "" {
				return errors.New("存在同名来源，请先修改名称")
			}
		}
		if t.Action == "uninstall" {
			if src != nil {
				src.Nodes = nil
				src.Enabled = false
				src.Removed = true
				src.Revision++
				src.Updated = time.Now().Unix()
			}
			return nil
		}
		if !validName(name) || instance == "" || !strings.HasPrefix(link, "vless://") || len(link) > 4096 {
			return errors.New("无效的托管节点")
		}
		p := parseLink(link)
		if !normalize(p) || field(p, "type") != "vless" || p["reality-opts"] == nil {
			return errors.New("无效的托管 VLESS 参数")
		}
		if src == nil {
			st.Sources = append(st.Sources, source{SourceInfo: SourceInfo{ID: token(12), Managed: true, NodeID: nodeID}})
			src = &st.Sources[len(st.Sources)-1]
		} else if !src.Removed && src.Instance != instance {
			return errors.New("托管实例不匹配")
		}
		if t.Action == "install" {
			src.Enabled = t.Publish
		}
		p["name"] = "VLESS"
		src.Name = name
		src.Nodes = []proxy{p}
		src.Revision++
		src.Instance = instance
		src.Removed = false
		src.Updated = time.Now().Unix()
		return nil
	})
}
