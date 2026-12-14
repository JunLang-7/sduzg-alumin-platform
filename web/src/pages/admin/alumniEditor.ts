import type { DataDomain } from '../../types/auth';
import type {
  AlumniEnrollment,
  AlumniEnrollmentFileGroup,
  AlumniEnrollmentInput,
  AlumniFileItem,
  AlumniFileListResponse,
  AlumniFileType,
  AlumniListItem,
  AlumniProfile,
  AlumniProfilePayload,
  TrainingLevel,
} from '../../types/alumni';
import { EXPLICIT_TRAINING_LEVELS, TRAINING_LEVEL_LABELS } from '../../types/alumni';
import { draftFilesToActivate } from '../../utils/alumniFiles';
import { isTrainingLevelDomainCode, resolveDomainForLevel } from '../../utils/alumniEnrollment';

export type FieldErrors = Record<string, string>;

export interface DraftEnrollment {
  key: string;
  id?: number;
  version?: number;
  data_domain_id?: number;
  training_level: TrainingLevel | '';
  grade: string;
  class_name?: string;
  cohort?: string;
  counselor?: string;
  mentor?: string;
  major?: string;
  training_mode?: string;
  remark?: string;
  files: AlumniFileItem[];
  removedFileIds: number[];
  uploadedDraftIds: number[];
  /** 已保存学籍的删除标记：保存全部修改后才真正软删除。 */
  deleted: boolean;
}

/** 个人信息表单值，由页面表单持有，编辑器只负责回填与提交。 */
export interface AlumniPersonalValues {
  name?: string;
  gender?: string;
  mobile?: string;
  email?: string;
  industry?: string;
  work_unit?: string;
  position?: string;
  mailing_address?: string;
}

export interface AlumniEditorContext {
  domains: DataDomain[];
  filesManageable: boolean;
}

export interface AlumniEditorApi {
  detail(id: number | string): Promise<AlumniProfile>;
  listFiles(id: number, includeDraft?: boolean): Promise<AlumniFileListResponse>;
  create(payload: AlumniProfilePayload): Promise<AlumniProfile>;
  update(id: number, payload: AlumniProfilePayload): Promise<AlumniProfile | null>;
  uploadFile(
    id: number,
    enrollmentId: number,
    fileType: AlumniFileType,
    file: File,
  ): Promise<AlumniFileItem>;
  deleteDraftFile(alumniId: number, enrollmentId: number, fileId: number): Promise<void>;
  downloadFile(alumniId: number, enrollmentId: number, fileId: number): Promise<void>;
}

export type EditorNoticeType = 'success' | 'error' | 'info';
export type EditorNotice = (type: EditorNoticeType, text: string) => void;

/** 保存结果：超时与失败必须分开，超时后服务端可能已经保存。 */
export type SaveOutcome =
  'saved' | 'timeout' | 'conflict' | 'failed' | 'invalid' | 'needs-verification';

type SaveFailure = Exclude<SaveOutcome, 'saved' | 'invalid' | 'needs-verification'>;

export type EditorTab = 'personal' | 'records';

export interface AlumniEditorState {
  modalOpen: boolean;
  loading: boolean;
  saving: boolean;
  editing: AlumniProfile | null;
  drafts: DraftEnrollment[];
  fieldErrors: FieldErrors;
  activeTab: EditorTab;
  uploadingKey: string | null;
  personalValues: AlumniPersonalValues | null;
  /** 保存超时后结果未知：需要先核对服务端是否已保存，且不能清理本次会话的附件。 */
  needsVerification: boolean;
}

export interface AlumniEditorOptions {
  api: AlumniEditorApi;
  /** 每次操作时读取当前用户权限，避免把权限闭包固化在编辑器实例里。 */
  getContext: () => AlumniEditorContext;
  notice?: EditorNotice;
  /** 保存成功后通知页面刷新列表。 */
  onSaved?: () => void | Promise<void>;
}

interface UnconfirmedDraftFile {
  enrollmentId: number;
  fileId: number;
}

export function levelLabel(level?: string): string {
  if (level && level in TRAINING_LEVEL_LABELS) {
    return TRAINING_LEVEL_LABELS[level as TrainingLevel];
  }
  return '待核验';
}

export function defaultLevelForDomain(domain?: DataDomain): TrainingLevel {
  if (domain?.code === 'undergraduate') return 'undergraduate';
  return 'master';
}

export function enrollmentSummary(enrollment: {
  training_level: string;
  grade: string;
  data_domain_name?: string;
}): string {
  return `${enrollment.grade ? `${enrollment.grade}级` : '年级未填'} ${levelLabel(enrollment.training_level)}${
    enrollment.data_domain_name ? ` · ${enrollment.data_domain_name}` : ''
  }`;
}

let draftCounter = 0;
function newDraftKey(): string {
  draftCounter += 1;
  return `new-${Date.now()}-${draftCounter}`;
}

export function blankEnrollmentDraft(domain?: DataDomain): DraftEnrollment {
  return {
    key: newDraftKey(),
    data_domain_id: domain?.id,
    training_level: defaultLevelForDomain(domain),
    grade: '',
    files: [],
    removedFileIds: [],
    uploadedDraftIds: [],
    deleted: false,
  };
}

export function buildDraftsFromProfile(
  profile: AlumniProfile,
  fileGroups: AlumniEnrollmentFileGroup[],
): DraftEnrollment[] {
  const filesByEnrollment = new Map<number, AlumniFileItem[]>();
  fileGroups.forEach((group) => {
    filesByEnrollment.set(group.enrollment_id, [...group.degree_archive, ...group.academic_record]);
  });
  return profile.enrollments.map((enrollment: AlumniEnrollment) => ({
    key: `existing-${enrollment.id}`,
    id: enrollment.id,
    version: enrollment.version,
    data_domain_id: enrollment.data_domain_id,
    training_level: enrollment.training_level,
    grade: enrollment.grade,
    class_name: enrollment.class_name,
    cohort: enrollment.cohort,
    counselor: enrollment.counselor,
    mentor: enrollment.mentor,
    major: enrollment.major,
    training_mode: enrollment.training_mode,
    remark: enrollment.remark,
    files: filesByEnrollment.get(enrollment.id) ?? [],
    removedFileIds: [],
    uploadedDraftIds: [],
    deleted: false,
  }));
}

export function personalValuesFromProfile(profile: AlumniProfile): AlumniPersonalValues {
  return {
    name: profile.name,
    gender: profile.gender,
    mobile: profile.mobile,
    email: profile.email,
    industry: profile.industry,
    work_unit: profile.work_unit,
    position: profile.position,
    mailing_address: profile.mailing_address,
  };
}

/** 校验学籍草稿；姓名等个人信息由页面表单规则负责。 */
export function validateEnrollmentDrafts(
  drafts: DraftEnrollment[],
  options: { creating: boolean; domains: DataDomain[] },
): FieldErrors {
  const errors: FieldErrors = {};
  const activeDrafts = drafts.filter((draft) => !draft.deleted);
  // 编辑已有档案时，前端只看到当前管理员可见的学籍，无法判断是否还有隐藏学籍；
  // “至少保留一段有效学籍”由服务端按全量有效学籍校验，避免误拦删除最后一段可见学籍的场景。
  if (options.creating && activeDrafts.length === 0) {
    errors['enrollments.required'] = '至少需要保留一段有效学籍';
  }
  activeDrafts.forEach((draft) => {
    if (!draft.grade.trim()) {
      errors[`${draft.key}.grade`] = '请输入年级';
    }
    if (!draft.data_domain_id) {
      errors[`${draft.key}.data_domain_id`] = '请选择培养类别';
    }
    if (!draft.training_level) {
      errors[`${draft.key}.training_level`] = '请选择培养层次';
    } else if (!draft.id && !EXPLICIT_TRAINING_LEVELS.includes(draft.training_level)) {
      errors[`${draft.key}.training_level`] = '新增学籍需明确选择本科、硕士或博士';
    } else if (draft.data_domain_id) {
      const domain = options.domains.find((item) => item.id === draft.data_domain_id);
      if (
        domain &&
        draft.training_level !== 'unverified' &&
        !isTrainingLevelDomainCode(draft.training_level, domain.code)
      ) {
        errors[`${draft.key}.data_domain_id`] = '培养类别与培养层次不匹配';
      }
    }
  });
  return errors;
}

export function buildEnrollmentInputs(drafts: DraftEnrollment[]): AlumniEnrollmentInput[] {
  return drafts.map((draft) => {
    if (draft.deleted) {
      // 删除只提交明确选中的这一段，其余字段与附件变更留空。
      return {
        id: draft.id,
        version: draft.version,
        deleted: true,
        data_domain_id: draft.data_domain_id ?? 0,
        training_level: draft.training_level || 'unverified',
        grade: draft.grade,
      };
    }
    return {
      ...(draft.id ? { id: draft.id } : {}),
      ...(draft.version ? { version: draft.version } : {}),
      data_domain_id: draft.data_domain_id as number,
      training_level: draft.training_level as TrainingLevel,
      grade: draft.grade.trim(),
      class_name: draft.class_name,
      cohort: draft.cohort,
      counselor: draft.counselor,
      mentor: draft.mentor,
      major: draft.major,
      training_mode: draft.training_mode,
      remark: draft.remark,
      activate_file_ids: draftFilesToActivate(draft.files, draft.uploadedDraftIds),
      remove_file_ids: draft.removedFileIds,
    };
  });
}

export function buildProfilePayload(
  values: AlumniPersonalValues,
  drafts: DraftEnrollment[],
  editing: AlumniProfile | null,
): AlumniProfilePayload {
  return {
    ...(editing ? { version: editing.version } : {}),
    name: String(values.name ?? '').trim(),
    gender: values.gender,
    mobile: values.mobile,
    email: values.email,
    industry: values.industry,
    work_unit: values.work_unit,
    position: values.position,
    mailing_address: values.mailing_address,
    enrollments: buildEnrollmentInputs(drafts),
  };
}

/** 本次会话上传但尚未确认（保存）的草稿文件；正式附件不在此列。 */
export function collectUnconfirmedDraftFiles(drafts: DraftEnrollment[]): UnconfirmedDraftFile[] {
  return drafts.flatMap((draft) =>
    draft.id
      ? draft.uploadedDraftIds.map((fileId) => ({ enrollmentId: draft.id as number, fileId }))
      : [],
  );
}

export function classifySaveError(error: unknown): SaveFailure {
  const err = error as Error & { status?: number };
  const message = err?.message ?? '';
  // 请求超时说明服务端可能已经提交：既不提示失败，也不清理本次会话的附件。
  if (/timeout|timed ?out|超时/i.test(message)) {
    return 'timeout';
  }
  // 服务端的“至少保留一段有效学籍”也是 409，但应直接提示原因，而不是引导重新加载。
  const lastEnrollment = /至少保留一段有效学籍/.test(message);
  const conflict =
    !lastEnrollment && (err?.status === 409 || /409|已被其他管理员|重新加载/.test(message));
  return conflict ? 'conflict' : 'failed';
}

function errorText(error: unknown, fallback: string): string {
  const err = error as Error;
  return err?.message || fallback;
}

function initialState(): AlumniEditorState {
  return {
    modalOpen: false,
    loading: false,
    saving: false,
    editing: null,
    drafts: [],
    fieldErrors: {},
    activeTab: 'personal',
    uploadingKey: null,
    personalValues: null,
    needsVerification: false,
  };
}

/**
 * 校友编辑器：草稿、版本、本次上传的草稿文件及其清理都收在这里。
 * 页面只负责列表、布局与表单渲染，不再持有草稿生命周期。
 */
export class AlumniEditorController {
  private state: AlumniEditorState = initialState();
  private listeners = new Set<() => void>();
  /** 编辑器内的请求统一编号：关闭、切换记录后旧响应直接丢弃。 */
  private requestSeq = 0;
  /** 编辑会话编号：上传等副作用绑定到具体会话，迟到结果不得影响新会话。 */
  private sessionToken = 0;

  private readonly api: AlumniEditorApi;
  private readonly getContext: () => AlumniEditorContext;
  private readonly notice: EditorNotice;
  private readonly onSaved?: () => void | Promise<void>;

  constructor(options: AlumniEditorOptions) {
    this.api = options.api;
    this.getContext = options.getContext;
    this.notice = options.notice ?? (() => undefined);
    this.onSaved = options.onSaved;
  }

  getSnapshot = (): AlumniEditorState => this.state;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  private update(patch: Partial<AlumniEditorState>) {
    this.state = { ...this.state, ...patch };
    this.listeners.forEach((listener) => listener());
  }

  private beginRequest(): number {
    this.requestSeq += 1;
    return this.requestSeq;
  }

  private isCurrent(seq: number): boolean {
    return seq === this.requestSeq;
  }

  private invalidateSession(): number {
    this.sessionToken += 1;
    this.requestSeq += 1;
    return this.sessionToken;
  }

  private isSessionCurrent(token: number): boolean {
    return token === this.sessionToken;
  }

  private async cleanupUnconfirmedDrafts(
    alumniId: number | undefined,
    drafts: DraftEnrollment[],
  ): Promise<void> {
    if (!alumniId) return;
    await Promise.all(
      collectUnconfirmedDraftFiles(drafts).map(async ({ enrollmentId, fileId }) => {
        try {
          await this.api.deleteDraftFile(alumniId, enrollmentId, fileId);
        } catch {
          // 草稿清理失败不应阻止关闭或重新加载，正式附件不受影响。
        }
      }),
    );
  }

  /**
   * 丢弃本次会话：清理未确认草稿并关闭编辑器。
   * 保存超时或保存仍在进行时结果未知，服务端可能已保存并激活附件，此时绝不删除。
   */
  async discard(): Promise<void> {
    const { editing, drafts, needsVerification, saving } = this.state;
    // 使本次编辑会话失效：取消未返回的详情请求，并让迟到的上传自行清理。
    this.invalidateSession();
    if (needsVerification || saving) {
      this.notice(
        'info',
        '上次保存结果未确认，已保留服务端可能已保存的附件；请在列表中核对后再操作。',
      );
    } else {
      await this.cleanupUnconfirmedDrafts(editing?.id, drafts);
    }
    this.update(initialState());
  }

  async open(record: Pick<AlumniListItem, 'id'> | { id: number }): Promise<void> {
    await this.discard();
    const seq = this.beginRequest();
    this.update({ modalOpen: true, loading: true });
    try {
      const profile = await this.api.detail(record.id);
      if (!this.isCurrent(seq)) return;
      let fileGroups: AlumniEnrollmentFileGroup[] = [];
      if (this.getContext().filesManageable) {
        const files = await this.api.listFiles(record.id, false);
        if (!this.isCurrent(seq)) return;
        fileGroups = files.enrollments ?? [];
      }
      this.update({
        editing: profile,
        drafts: buildDraftsFromProfile(profile, fileGroups),
        personalValues: personalValuesFromProfile(profile),
        fieldErrors: {},
        activeTab: 'personal',
      });
    } catch (error) {
      if (!this.isCurrent(seq)) return;
      this.notice('error', errorText(error, '校友详情加载失败'));
      this.update(initialState());
    } finally {
      if (this.isCurrent(seq)) {
        this.update({ loading: false });
      }
    }
  }

  async create(): Promise<void> {
    await this.discard();
    this.update({
      modalOpen: true,
      loading: false,
      drafts: [blankEnrollmentDraft(this.getContext().domains[0])],
      fieldErrors: {},
      activeTab: 'personal',
      personalValues: null,
    });
  }

  setActiveTab(activeTab: EditorTab) {
    this.update({ activeTab });
  }

  updateDraft(key: string, patch: Partial<DraftEnrollment>) {
    this.update({
      drafts: this.state.drafts.map((draft) =>
        draft.key === key ? { ...draft, ...patch } : draft,
      ),
      fieldErrors: withoutDraftErrors(this.state.fieldErrors, key),
    });
  }

  addEnrollment() {
    const fieldErrors = { ...this.state.fieldErrors };
    delete fieldErrors['enrollments.required'];
    this.update({
      drafts: [...this.state.drafts, blankEnrollmentDraft(this.getContext().domains[0])],
      fieldErrors,
    });
  }

  removeEnrollment(key: string) {
    this.update({ drafts: this.state.drafts.filter((draft) => draft.key !== key) });
  }

  /** 已有学籍只能在保存全部修改后软删除；编辑期间可撤销标记。 */
  toggleEnrollmentDeleted(key: string, deleted: boolean) {
    this.update({
      drafts: this.state.drafts.map((draft) =>
        draft.key === key
          ? {
              ...draft,
              deleted,
              // 删除学籍时不再处理附件变更，撤销后由管理员重新决定。
              removedFileIds: deleted ? [] : draft.removedFileIds,
            }
          : draft,
      ),
      fieldErrors: withoutDraftErrors(this.state.fieldErrors, key),
    });
  }

  changeLevel(draft: DraftEnrollment, level: TrainingLevel) {
    const resolved = resolveDomainForLevel(this.getContext().domains, level, draft.data_domain_id);
    this.updateDraft(draft.key, { training_level: level, data_domain_id: resolved.domainID });
    if (resolved.needsChoice) {
      this.notice('info', '该层次对应多个培养类别，请选择正确的类别');
    }
  }

  async upload(draft: DraftEnrollment, fileType: AlumniFileType, file: File): Promise<void> {
    const editing = this.state.editing;
    if (!editing || !draft.id) {
      this.notice('info', '请先保存该段学籍，再上传档案');
      return;
    }
    const alumniId = editing.id;
    const enrollmentId = draft.id;
    const session = this.sessionToken;
    const uploadingKey = `${draft.key}-${fileType}`;
    this.update({ uploadingKey });
    try {
      const uploaded = await this.api.uploadFile(alumniId, enrollmentId, fileType, file);
      if (!this.isSessionCurrent(session)) {
        // 上传期间已关闭或切换到其他记录：这份草稿不属于当前会话，
        // 立刻自行删除，不写当前编辑器状态，也不提示。
        await this.deleteDraftQuietly(alumniId, enrollmentId, uploaded.id);
        return;
      }
      this.update({
        drafts: this.state.drafts.map((item) =>
          item.key === draft.key
            ? {
                ...item,
                files: [...item.files, uploaded],
                uploadedDraftIds: [...item.uploadedDraftIds, uploaded.id],
              }
            : item,
        ),
      });
      this.notice('success', `${FILE_TYPE_LABELS[fileType]}已加入草稿，保存全部修改后生效`);
    } catch (error) {
      if (this.isSessionCurrent(session)) {
        this.notice('error', errorText(error, '文件上传失败'));
      }
    } finally {
      if (this.isSessionCurrent(session) && this.state.uploadingKey === uploadingKey) {
        this.update({ uploadingKey: null });
      }
    }
  }

  private async deleteDraftQuietly(
    alumniId: number,
    enrollmentId: number,
    fileId: number,
  ): Promise<void> {
    try {
      await this.api.deleteDraftFile(alumniId, enrollmentId, fileId);
    } catch {
      // 会话已失效时的兜底清理；失败不影响当前会话。
    }
  }

  async removeFile(draft: DraftEnrollment, file: AlumniFileItem): Promise<void> {
    const editing = this.state.editing;
    if (!editing || !draft.id) return;
    if (file.status !== 'draft') {
      this.updateDraft(draft.key, { removedFileIds: [...draft.removedFileIds, file.id] });
      return;
    }
    try {
      await this.api.deleteDraftFile(editing.id, draft.id, file.id);
      this.update({
        drafts: this.state.drafts.map((item) =>
          item.key === draft.key
            ? {
                ...item,
                files: item.files.filter((candidate) => candidate.id !== file.id),
                uploadedDraftIds: item.uploadedDraftIds.filter((id) => id !== file.id),
              }
            : item,
        ),
      });
      this.notice('success', '草稿文件已删除');
    } catch (error) {
      this.notice('error', errorText(error, '草稿文件删除失败'));
    }
  }

  undoRemoveFile(draft: DraftEnrollment, fileId: number) {
    this.updateDraft(draft.key, {
      removedFileIds: draft.removedFileIds.filter((id) => id !== fileId),
    });
  }

  async download(draft: DraftEnrollment, file: AlumniFileItem): Promise<void> {
    const editing = this.state.editing;
    if (!editing || !draft.id) return;
    try {
      await this.api.downloadFile(editing.id, draft.id, file.id);
    } catch (error) {
      this.notice('error', errorText(error, '下载失败'));
    }
  }

  async save(values: AlumniPersonalValues): Promise<SaveOutcome> {
    const { editing, drafts, needsVerification } = this.state;
    if (needsVerification) {
      // 上次保存超时，服务端可能已经提交；必须先核对再重试，避免重复建档。
      this.notice('info', '上次保存结果未确认，请重新加载核对后再保存');
      return 'needs-verification';
    }
    const errors = validateEnrollmentDrafts(drafts, {
      creating: !editing,
      domains: this.getContext().domains,
    });
    if (!String(values.name ?? '').trim()) {
      errors.name = '请输入姓名';
    }
    if (Object.keys(errors).length > 0) {
      this.update({ fieldErrors: errors, activeTab: 'records' });
      this.notice('error', '请检查标记的字段后再保存');
      return 'invalid';
    }

    this.update({ fieldErrors: {}, saving: true });
    const payload = buildProfilePayload(values, drafts, editing);
    try {
      if (editing) {
        const saved = await this.api.update(editing.id, payload);
        if (saved) {
          this.notice('success', '校友档案已保存');
        } else {
          // 删除自己最后可维护的一段后不再拥有该校友，属于保存成功。
          this.notice('success', '修改已保存；该校友已不在你可维护的范围内，已返回列表');
        }
      } else {
        await this.api.create(payload);
        this.notice('success', '校友档案已新增');
      }
      this.invalidateSession();
      this.update(initialState());
      await this.onSaved?.();
      return 'saved';
    } catch (error) {
      const outcome = classifySaveError(error);
      if (outcome === 'timeout') {
        // 超时不按失败处理：保留草稿与附件，进入待核对状态并拦截再次保存。
        this.update({ needsVerification: true });
        this.notice(
          'info',
          '保存请求超时，服务端可能已经保存。请刷新列表核对后再操作，本次附件不会被清理。',
        );
        return 'timeout';
      }
      if (outcome === 'failed') {
        this.notice('error', errorText(error, '保存失败'));
      }
      return outcome;
    } finally {
      this.update({ saving: false });
    }
  }
}

const FILE_TYPE_LABELS: Record<AlumniFileType, string> = {
  degree_archive: '学位档案',
  academic_record: '学籍档案',
};

function withoutDraftErrors(errors: FieldErrors, key: string): FieldErrors {
  const next = { ...errors };
  Object.keys(next).forEach((fieldKey) => {
    if (fieldKey.startsWith(`${key}.`)) delete next[fieldKey];
  });
  return next;
}
