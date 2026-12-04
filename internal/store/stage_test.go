package store

import (
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestStageOrderAndCount(t *testing.T) {
	st := newTestStore(t)
	courseID, err := st.CreateCourse("课程", "")
	if err != nil {
		t.Fatal(err)
	}

	s1, _ := st.CreateStage(courseID, "第一阶段")
	s2, _ := st.CreateStage(courseID, "第二阶段")

	if _, err := st.CreateLesson(courseID, s1, "第一讲", "a.mp4"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateLesson(courseID, s1, "第二讲", "b.mp4"); err != nil {
		t.Fatal(err)
	}

	stages, err := st.StagesByCourse(courseID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 2 || stages[0].ID != s1 || stages[1].ID != s2 {
		t.Fatalf("阶段顺序不对: %+v", stages)
	}
	if stages[0].LessonCount != 2 || stages[1].LessonCount != 0 {
		t.Fatalf("阶段小节数不对: %+v", stages)
	}

	if err := st.MoveStage(s2, -1); err != nil {
		t.Fatal(err)
	}
	stages, _ = st.StagesByCourse(courseID)
	if stages[0].ID != s2 {
		t.Fatalf("上移没生效: %+v", stages)
	}
}

// 拖拽排序：按给定顺序重排，且不能影响别的课程。
func TestReorderStages(t *testing.T) {
	st := newTestStore(t)
	courseID, _ := st.CreateCourse("课程", "")
	a, _ := st.CreateStage(courseID, "A")
	b, _ := st.CreateStage(courseID, "B")
	c, _ := st.CreateStage(courseID, "C")

	other, _ := st.CreateCourse("另一门", "")
	x, _ := st.CreateStage(other, "X")

	if err := st.ReorderStages(courseID, []int64{c, a, b}); err != nil {
		t.Fatal(err)
	}
	stages, _ := st.StagesByCourse(courseID)
	if len(stages) != 3 || stages[0].ID != c || stages[1].ID != a || stages[2].ID != b {
		t.Fatalf("重排结果不对: %+v", stages)
	}

	// 只传部分 id 时，没传到的阶段不能被删掉或提到前面
	if err := st.ReorderStages(courseID, []int64{b, c}); err != nil {
		t.Fatal(err)
	}
	stages, _ = st.StagesByCourse(courseID)
	if len(stages) != 3 || stages[0].ID != b || stages[1].ID != c {
		t.Fatalf("部分重排结果不对: %+v", stages)
	}

	// 别的课程的阶段顺序不受影响
	others, _ := st.StagesByCourse(other)
	if len(others) != 1 || others[0].ID != x {
		t.Errorf("别的课程被改到了: %+v", others)
	}
}

// 首页课程卡要显示阶段数。
func TestCourseStageCount(t *testing.T) {
	st := newTestStore(t)
	courseID, _ := st.CreateCourse("课程", "")
	if _, err := st.CreateStage(courseID, "第一阶段"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateStage(courseID, "第二阶段"); err != nil {
		t.Fatal(err)
	}

	course, err := st.GetCourse(courseID)
	if err != nil {
		t.Fatal(err)
	}
	if course.StageCount != 2 {
		t.Errorf("阶段数不对: %d", course.StageCount)
	}

	list, _ := st.ListCourses()
	if len(list) != 1 || list[0].StageCount != 2 {
		t.Errorf("列表里的阶段数不对: %+v", list)
	}
}

// 删阶段不能连带删掉视频，小节要退回未分阶段。
func TestDeleteStageKeepsLessons(t *testing.T) {
	st := newTestStore(t)
	courseID, _ := st.CreateCourse("课程", "")
	stageID, _ := st.CreateStage(courseID, "第一阶段")
	lessonID, err := st.CreateLesson(courseID, stageID, "第一讲", "a.mp4")
	if err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteStage(stageID); err != nil {
		t.Fatal(err)
	}

	lesson, err := st.GetLesson(lessonID)
	if err != nil {
		t.Fatalf("小节被连带删除了: %v", err)
	}
	if lesson.StageID != 0 {
		t.Errorf("小节应退回未分阶段，实际 stage_id=%d", lesson.StageID)
	}
	if stages, _ := st.StagesByCourse(courseID); len(stages) != 0 {
		t.Errorf("阶段没删干净: %+v", stages)
	}
}

// 跨阶段移动后，上移只在同一阶段内交换。
func TestMoveLessonWithinStage(t *testing.T) {
	st := newTestStore(t)
	courseID, _ := st.CreateCourse("课程", "")
	s1, _ := st.CreateStage(courseID, "第一阶段")
	s2, _ := st.CreateStage(courseID, "第二阶段")

	a, _ := st.CreateLesson(courseID, s1, "A", "a.mp4")
	b, _ := st.CreateLesson(courseID, s1, "B", "b.mp4")
	c, _ := st.CreateLesson(courseID, s2, "C", "c.mp4")

	// B 上移到 A 之前，不会串到别的阶段
	if err := st.MoveLesson(b, -1); err != nil {
		t.Fatal(err)
	}
	lessons, _ := st.LessonsByCourse(courseID)
	if lessons[0].ID != b || lessons[1].ID != a {
		t.Fatalf("阶段内上移没生效: %+v", lessons)
	}

	// 把 C 移到第一阶段，它会排到该阶段末尾
	if err := st.MoveLessonToStage(c, s1); err != nil {
		t.Fatal(err)
	}
	lesson, _ := st.GetLesson(c)
	if lesson.StageID != s1 {
		t.Fatalf("跨阶段移动失败: %+v", lesson)
	}
	units, _ := st.LessonsByCourse(courseID)
	if units[len(units)-1].ID != c {
		t.Errorf("移入阶段后应排在该阶段末尾")
	}

	// 移回未分阶段
	if err := st.MoveLessonToStage(c, 0); err != nil {
		t.Fatal(err)
	}
	lesson, _ = st.GetLesson(c)
	if lesson.StageID != 0 {
		t.Errorf("移回未分阶段失败: %+v", lesson)
	}
}

// 批量换阶段：只动本课程的小节，已在该阶段的跳过，别的课程的阶段拒收。
func TestMoveLessonsToStage(t *testing.T) {
	st := newTestStore(t)
	courseID, _ := st.CreateCourse("课程", "")
	s1, _ := st.CreateStage(courseID, "第一阶段")
	s2, _ := st.CreateStage(courseID, "第二阶段")

	a, _ := st.CreateLesson(courseID, s1, "A", "a.mp4")
	b, _ := st.CreateLesson(courseID, s1, "B", "b.mp4")
	c, _ := st.CreateLesson(courseID, s2, "C", "c.mp4")

	other, _ := st.CreateCourse("另一门", "")
	otherStage, _ := st.CreateStage(other, "别的阶段")
	d, _ := st.CreateLesson(other, otherStage, "D", "d.mp4")

	n, err := st.MoveLessonsToStage([]int64{a, c, 9999}, s2)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应只移动 1 个（C 已在目标阶段、9999 不存在），实际 %d", n)
	}
	if l, _ := st.GetLesson(a); l.StageID != s2 {
		t.Errorf("A 没移过去: %+v", l)
	}
	if l, _ := st.GetLesson(c); l.StageID != s2 {
		t.Errorf("C 不该被改动: %+v", l)
	}

	// 目标阶段属于别的课程：一个都不该动
	n, err = st.MoveLessonsToStage([]int64{b}, otherStage)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("跨课程阶段应拒绝，却移动了 %d 个", n)
	}
	if l, _ := st.GetLesson(b); l.StageID != s1 {
		t.Errorf("B 被挪到了别的课程的阶段: %+v", l)
	}

	// 移回未分阶段
	if n, err := st.MoveLessonsToStage([]int64{a, c}, 0); err != nil || n != 2 {
		t.Fatalf("移回未分阶段失败: n=%d err=%v", n, err)
	}
	for _, id := range []int64{a, c} {
		if l, _ := st.GetLesson(id); l.StageID != 0 {
			t.Errorf("小节 %d 没回到未分阶段: %+v", id, l)
		}
	}

	// 别的课程的小节不受影响
	if l, _ := st.GetLesson(d); l.StageID != otherStage {
		t.Errorf("另一门课的小节被动了: %+v", l)
	}
}
