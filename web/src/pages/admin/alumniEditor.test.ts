import { describe, expect, it, vi } from 'vitest';
import type { DataDomain } from '../../types/auth';
import type {
  AlumniEnrollmentFileGroup,
  AlumniFileItem,
  AlumniFileType,
  AlumniProfile,
} from '../../types/alumni';
import type { AlumniEditorApi, EditorNoticeType } from './alumniEditor';
import { AlumniEditorController } from './alumniEditor';

const domains: DataDomain[] = [{ id: 2, code: 'mpa', name: 'MPA' }];

function profile(id: number, enrollmentId: number): AlumniProfile {
  return {
    id,
    name: `校友${id}`,
    gender: '男',
    mobile: '13800000000',
    version: 3,
    enrollments: [
      {
        id: enrollmentId,
        data_domain_id: 2,
        training_level: 'master',
        grade: '2020',
        version: 1,
      },
    ],
  };
}

function file(
  id: number,
  enrollmentId: number,
  fileType: AlumniFileType = 'degree_archive',
  status: AlumniFileItem['status'] = 'draft',
): AlumniFileItem {
  return {
    id,
    enrollment_id: enrollmentId,
    file_type: fileType,
    original_name: `${id}.pdf`,
    file_size: 10,
    mime_type: 'application/pdf',
    status,
    created_at: '',
  };
}

function fileGroups(enrollmentId: number): AlumniEnrollmentFileGroup[] {
  return [
    {
      enrollment_id: enrollmentId,
      degree_archive: [file(enrollmentId + 100, enrollmentId, 'degree_archive', 'active')],
      academic_record: [],
    },
  ];
}

interface SetupOptions {
  filesManageable?: boolean;
  update?: AlumniEditorApi['update'];
  uploadFile?: AlumniEditorApi['uploadFile'];
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise;
    reject = rejectPromise;
  });
  return { promise, resolve, reject };
}

function setup(options: SetupOptions = {}) {
  const notices: Array<{ type: EditorNoticeType; text: string }> = [];
  const onSaved = vi.fn();
  const api: AlumniEditorApi = {
    detail: vi.fn(async (id) => profile(Number(id), Number(id) + 10)),
    listFiles: vi.fn(async (id) => ({
      alumni_id: Number(id),
      enrollments: fileGroups(Number(id) + 10),
    })),
    create: vi.fn(async () => profile(99, 109)),
    update: options.update ?? vi.fn(async () => profile(1, 11)),
    uploadFile:
      options.uploadFile ??
      vi.fn(async (_id, enrollmentId, fileType) => file(55, enrollmentId, fileType)),
    deleteDraftFile: vi.fn(async () => undefined),
    downloadFile: vi.fn(async () => undefined),
  };
  const editor = new AlumniEditorController({
    api,
    getContext: () => ({ domains, filesManageable: options.filesManageable ?? true }),
    notice: (type, text) => notices.push({ type, text }),
    onSaved,
  });
  return { api, editor, notices, onSaved };
}

function deletedCalls(api: AlumniEditorApi) {
  return vi.mocked(api.deleteDraftFile).mock.calls;
}

describe('校友编辑器', () => {
  it('打开编辑时按档案构建草稿并合并附件', async () => {
    const { api, editor } = setup();

    await editor.open({ id: 1 });

    const state = editor.getSnapshot();
    expect(state.modalOpen).toBe(true);
    expect(state.loading).toBe(false);
    expect(state.editing?.id).toBe(1);
    expect(state.drafts).toHaveLength(1);
    expect(state.drafts[0]).toMatchObject({ id: 11, grade: '2020', version: 1 });
    expect(state.drafts[0].files.map((item) => item.id)).toEqual([111]);
    expect(state.personalValues).toMatchObject({ name: '校友1', mobile: '13800000000' });
    expect(api.listFiles).toHaveBeenCalledWith(1, false);
  });

  it('没有附件权限时不请求附件列表', async () => {
    const { api, editor } = setup({ filesManageable: false });

    await editor.open({ id: 1 });

    expect(api.listFiles).not.toHaveBeenCalled();
    expect(editor.getSnapshot().drafts[0].files).toEqual([]);
  });

  it('新增时给出一段默认学籍草稿', async () => {
    const { editor } = setup();

    await editor.create();

    const state = editor.getSnapshot();
    expect(state.modalOpen).toBe(true);
    expect(state.editing).toBeNull();
    expect(state.drafts).toHaveLength(1);
    expect(state.drafts[0]).toMatchObject({
      data_domain_id: 2,
      training_level: 'master',
      grade: '',
    });
  });

  it('关闭时清理本次会话上传的未确认草稿', async () => {
    const { api, editor } = setup();
    await editor.open({ id: 1 });
    await editor.upload(editor.getSnapshot().drafts[0], 'degree_archive', new File(['x'], 'a.pdf'));

    await editor.discard();

    expect(deletedCalls(api)).toEqual([[1, 11, 55]]);
    expect(editor.getSnapshot()).toMatchObject({ modalOpen: false, drafts: [], editing: null });
  });

  it('切换记录时先清理上一条记录的未确认草稿', async () => {
    const { api, editor } = setup();
    await editor.open({ id: 1 });
    await editor.upload(
      editor.getSnapshot().drafts[0],
      'academic_record',
      new File(['x'], 'a.pdf'),
    );

    await editor.open({ id: 2 });

    expect(deletedCalls(api)).toEqual([[1, 11, 55]]);
    expect(editor.getSnapshot().editing?.id).toBe(2);
  });

  it('保存成功后不清理附件（服务端已转为正式附件）', async () => {
    const { api, editor } = setup();
    await editor.open({ id: 1 });
    await editor.upload(editor.getSnapshot().drafts[0], 'degree_archive', new File(['x'], 'a.pdf'));

    const outcome = await editor.save({ name: '校友1' });

    expect(outcome).toBe('saved');
    expect(deletedCalls(api)).toEqual([]);
    expect(vi.mocked(api.update).mock.calls[0][1].enrollments[0].activate_file_ids).toEqual([55]);
    expect(editor.getSnapshot().modalOpen).toBe(false);
  });

  it('保存超时按结果未知处理，不清理已关联附件', async () => {
    const update = vi.fn(async () => {
      throw new Error('timeout of 15000ms exceeded');
    });
    const { api, editor } = setup({ update });
    await editor.open({ id: 1 });
    await editor.upload(editor.getSnapshot().drafts[0], 'degree_archive', new File(['x'], 'a.pdf'));

    const outcome = await editor.save({ name: '校友1' });

    expect(outcome).toBe('timeout');
    expect(deletedCalls(api)).toEqual([]);
    expect(editor.getSnapshot()).toMatchObject({ modalOpen: true, needsVerification: true });
    expect(editor.getSnapshot().drafts[0].uploadedDraftIds).toEqual([55]);

    // 结果未知时关闭也不能删除，服务端可能已保存并激活附件。
    await editor.discard();
    expect(deletedCalls(api)).toEqual([]);
  });

  it('保存失败后关闭会清理本次会话未确认草稿', async () => {
    const update = vi.fn(async () => {
      throw Object.assign(new Error('保存失败'), { status: 500 });
    });
    const { api, editor, notices } = setup({ update });
    await editor.open({ id: 1 });
    await editor.upload(editor.getSnapshot().drafts[0], 'degree_archive', new File(['x'], 'a.pdf'));

    const outcome = await editor.save({ name: '校友1' });

    expect(outcome).toBe('failed');
    // 保存失败时保留编辑现场，管理员可以重试；此时不清理草稿。
    expect(editor.getSnapshot().modalOpen).toBe(true);
    expect(deletedCalls(api)).toEqual([]);
    expect(notices.some((item) => item.type === 'error' && item.text === '保存失败')).toBe(true);

    await editor.discard();
    expect(deletedCalls(api)).toEqual([[1, 11, 55]]);
  });

  it('保存冲突后确认重新加载会清理未确认草稿', async () => {
    const update = vi.fn(async () => {
      throw Object.assign(new Error('该校友的数据已被其他管理员修改'), { status: 409 });
    });
    const { api, editor } = setup({ update });
    await editor.open({ id: 1 });
    await editor.upload(editor.getSnapshot().drafts[0], 'degree_archive', new File(['x'], 'a.pdf'));

    expect(await editor.save({ name: '校友1' })).toBe('conflict');
    expect(deletedCalls(api)).toEqual([]);

    // 页面在冲突确认框点“重新加载”，编辑器重新打开即丢弃旧会话。
    await editor.open({ id: 1 });
    expect(deletedCalls(api)).toEqual([[1, 11, 55]]);
  });

  it('保存超时后拦截再次保存，重新加载核对后恢复', async () => {
    const update = vi
      .fn<AlumniEditorApi['update']>()
      .mockRejectedValueOnce(new Error('timeout of 15000ms exceeded'))
      .mockResolvedValue(profile(1, 11));
    const { editor, notices } = setup({ update });
    await editor.open({ id: 1 });

    expect(await editor.save({ name: '校友1' })).toBe('timeout');
    expect(editor.getSnapshot().needsVerification).toBe(true);

    expect(await editor.save({ name: '校友1' })).toBe('needs-verification');
    expect(update).toHaveBeenCalledTimes(1);
    expect(notices.some((item) => item.text.includes('重新加载核对后再保存'))).toBe(true);

    await editor.open({ id: 1 });
    expect(editor.getSnapshot().needsVerification).toBe(false);
    expect(await editor.save({ name: '校友1' })).toBe('saved');
    expect(update).toHaveBeenCalledTimes(2);
  });

  it('上传中关闭：迟到成功会删除孤立草稿且不更新状态', async () => {
    const pending = deferred<AlumniFileItem>();
    const uploadFile = vi.fn(() => pending.promise);
    const { api, editor, notices } = setup({ uploadFile });
    await editor.open({ id: 1 });

    const uploading = editor.upload(
      editor.getSnapshot().drafts[0],
      'degree_archive',
      new File(['x'], 'a.pdf'),
    );
    await editor.discard();
    pending.resolve(file(55, 11));
    await uploading;

    expect(deletedCalls(api)).toEqual([[1, 11, 55]]);
    expect(editor.getSnapshot()).toMatchObject({ modalOpen: false, uploadingKey: null });
    expect(notices.some((item) => item.text.includes('已加入草稿'))).toBe(false);
  });

  it('上传中切换到 B：迟到成功不覆盖 B 的上传状态与草稿', async () => {
    const first = deferred<AlumniFileItem>();
    const second = deferred<AlumniFileItem>();
    const uploadFile = vi
      .fn<AlumniEditorApi['uploadFile']>()
      .mockImplementationOnce(() => first.promise)
      .mockImplementationOnce(() => second.promise);
    const { api, editor, notices } = setup({ uploadFile });

    await editor.open({ id: 1 });
    const uploadingA = editor.upload(
      editor.getSnapshot().drafts[0],
      'degree_archive',
      new File(['x'], 'a.pdf'),
    );

    await editor.open({ id: 2 });
    const uploadingB = editor.upload(
      editor.getSnapshot().drafts[0],
      'academic_record',
      new File(['y'], 'b.pdf'),
    );
    const uploadingBKey = editor.getSnapshot().uploadingKey;
    expect(uploadingBKey).toBe('existing-12-academic_record');

    first.resolve(file(55, 11));
    await uploadingA;

    expect(editor.getSnapshot().editing?.id).toBe(2);
    expect(editor.getSnapshot().uploadingKey).toBe(uploadingBKey);
    expect(editor.getSnapshot().drafts[0].files.map((item) => item.id)).not.toContain(55);
    expect(notices.some((item) => item.text.includes('已加入草稿'))).toBe(false);
    expect(deletedCalls(api)).toEqual([[1, 11, 55]]);

    second.resolve(file(56, 12, 'academic_record'));
    await uploadingB;

    expect(editor.getSnapshot().drafts[0].files.map((item) => item.id)).toContain(56);
    expect(editor.getSnapshot().uploadingKey).toBeNull();
  });

  it('校验失败不发起保存', async () => {
    const { api, editor } = setup();

    await editor.create();
    const outcome = await editor.save({ name: '' });

    expect(outcome).toBe('invalid');
    expect(api.create).not.toHaveBeenCalled();
    expect(editor.getSnapshot().activeTab).toBe('records');
    expect(editor.getSnapshot().fieldErrors.name).toBe('请输入姓名');
  });
});
