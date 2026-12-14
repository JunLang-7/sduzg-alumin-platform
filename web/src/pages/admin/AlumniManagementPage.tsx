import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  DeleteOutlined,
  DownloadOutlined,
  FileAddOutlined,
  FileTextOutlined,
  PlusOutlined,
  SearchOutlined,
  UndoOutlined,
  UploadOutlined,
} from '@ant-design/icons';
import {
  Alert,
  Button,
  Card,
  Dropdown,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Spin,
  Table,
  Tabs,
  Tag,
  Upload,
  message,
} from 'antd';
import type { MenuProps } from 'antd';
import type { ColumnsType, TablePaginationConfig } from 'antd/es/table';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { alumniApi } from '../../api/alumni';
import { PageHeader } from '../../components/PageHeader';
import { useAuthStore } from '../../store/authStore';
import type { DataDomain } from '../../types/auth';
import type {
  AlumniFileType,
  AlumniImportResult,
  AlumniListItem,
  AlumniQuery,
  TrainingLevel,
} from '../../types/alumni';
import { EXPLICIT_TRAINING_LEVELS, TRAINING_LEVEL_LABELS } from '../../types/alumni';
import { domainsForTrainingLevel } from '../../utils/alumniEnrollment';
import { canManageFiles, canReadSensitive } from '../../utils/access';
import { genderOptions, industryOptions, trainingModeOptions } from '../../utils/dictionaries';
import type { AlumniPersonalValues, DraftEnrollment, EditorTab } from './alumniEditor';
import { enrollmentSummary, levelLabel } from './alumniEditor';
import { useAlumniEditor } from './useAlumniEditor';

const defaultPageSize = 20;
const emptyDomains: DataDomain[] = [];

const FILE_TYPE_LABELS: Record<AlumniFileType, string> = {
  degree_archive: '学位档案',
  academic_record: '学籍档案',
};

export function AlumniManagementPage() {
  const user = useAuthStore((state) => state.user);
  const domains = user?.domains ?? emptyDomains;
  const sensitiveReadable = canReadSensitive(user);
  const filesManageable = canManageFiles(user);
  const [searchForm] = Form.useForm<AlumniQuery>();
  const [personalForm] = Form.useForm();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const urlKeyword = searchParams.get('keyword') || undefined;
  const [items, setItems] = useState<AlumniListItem[]>([]);
  const [total, setTotal] = useState(0);
  const [query, setQuery] = useState<AlumniQuery>({
    page: 1,
    page_size: defaultPageSize,
    keyword: urlKeyword,
  });
  const [loading, setLoading] = useState(false);
  const [importing, setImporting] = useState(false);
  const [importResult, setImportResult] = useState<AlumniImportResult | null>(null);
  const [importModalOpen, setImportModalOpen] = useState(false);
  const [importDomainID, setImportDomainID] = useState<number>();
  const dataRequestIdRef = useRef(0);
  const fileInputRef = useRef<HTMLInputElement>(null);

  const loadData = useCallback(async (nextQuery: AlumniQuery) => {
    const requestId = dataRequestIdRef.current + 1;
    dataRequestIdRef.current = requestId;
    setLoading(true);
    try {
      const result = await alumniApi.list(nextQuery);
      if (requestId !== dataRequestIdRef.current) {
        return;
      }
      setItems(result.items || []);
      setTotal(result.total || 0);
    } catch (error) {
      if (requestId !== dataRequestIdRef.current) {
        return;
      }
      const err = error as Error;
      message.error(err.message || '校友数据加载失败');
    } finally {
      if (requestId === dataRequestIdRef.current) {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void loadData(query);
  }, [loadData, query]);

  useEffect(() => {
    searchForm.setFieldsValue({ keyword: urlKeyword });
    setQuery((prev) => {
      if (prev.keyword === urlKeyword && prev.page === 1) {
        return prev;
      }
      return { ...prev, page: 1, keyword: urlKeyword };
    });
  }, [searchForm, urlKeyword]);

  const { editor, state: editorState } = useAlumniEditor({
    domains,
    filesManageable,
    onSaved: () => loadData(query),
  });

  useEffect(() => {
    if (editorState.personalValues) {
      personalForm.setFieldsValue(editorState.personalValues);
      return;
    }
    personalForm.resetFields();
  }, [editorState.personalValues, personalForm]);

  const handleReloadAfterTimeout = () => {
    const editing = editor.getSnapshot().editing;
    if (editing) {
      void editor.open({ id: editing.id });
    }
  };

  const handleSave = async () => {
    let values: AlumniPersonalValues;
    try {
      values = await personalForm.validateFields();
    } catch {
      editor.setActiveTab('personal');
      return;
    }
    const outcome = await editor.save(values);
    if (outcome !== 'conflict') {
      return;
    }
    Modal.confirm({
      title: '保存冲突',
      content: '该校友的数据已被其他管理员修改。请重新加载最新数据，核对后再保存。',
      okText: '重新加载',
      cancelText: '取消',
      onOk: async () => {
        const editing = editor.getSnapshot().editing;
        if (editing) {
          await editor.open({ id: editing.id });
        }
      },
    });
  };

  const handleRemove = useCallback(
    async (record: AlumniListItem) => {
      try {
        await alumniApi.remove(record.id);
        message.success('校友档案已删除');
        await loadData(query);
      } catch (error) {
        const err = error as Error;
        message.error(err.message || '删除失败');
      }
    },
    [loadData, query],
  );

  const columns = useMemo<ColumnsType<AlumniListItem>>(
    () => [
      { title: '姓名', dataIndex: 'name', fixed: 'left', width: 120 },
      {
        title: '学籍',
        dataIndex: 'enrollments',
        width: 340,
        render: (_value, record) => (
          <Space direction="vertical" size={2}>
            {(record.enrollments || []).map((enrollment) => (
              <Tag
                key={enrollment.id}
                color={enrollment.training_level === 'unverified' ? 'orange' : 'blue'}
              >
                {enrollmentSummary(enrollment)}
              </Tag>
            ))}
            {(!record.enrollments || record.enrollments.length === 0) && <span>-</span>}
          </Space>
        ),
      },
      { title: '行业', dataIndex: 'industry', width: 130 },
      ...(sensitiveReadable
        ? ([
            { title: '工作单位', dataIndex: 'work_unit', width: 220, ellipsis: true },
            { title: '手机号', dataIndex: 'mobile', width: 140 },
          ] as ColumnsType<AlumniListItem>)
        : []),
      {
        title: '操作',
        key: 'action',
        fixed: 'right',
        width: 184,
        render: (_, record) => (
          <Space size={4}>
            <Button type="link" size="small" onClick={() => navigate(`/alumni/${record.id}`)}>
              查看
            </Button>
            <Button type="link" size="small" onClick={() => void editor.open(record)}>
              编辑
            </Button>
            <Popconfirm
              title="删除校友档案"
              description={
                (record.enrollments?.length || 0) > 1
                  ? '该校友有多段学籍，当前不支持整人删除'
                  : '确认删除该校友档案？'
              }
              disabled={(record.enrollments?.length || 0) > 1}
              onConfirm={() => handleRemove(record)}
            >
              <Button
                type="link"
                size="small"
                danger
                disabled={(record.enrollments?.length || 0) > 1}
              >
                删除
              </Button>
            </Popconfirm>
          </Space>
        ),
      },
    ],
    [editor, handleRemove, navigate, sensitiveReadable],
  );

  const handleSearch = (values: AlumniQuery) => {
    const keyword = values.keyword?.trim();
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      if (keyword) next.set('keyword', keyword);
      else next.delete('keyword');
      return next;
    });
    setQuery({
      ...values,
      keyword,
      page: 1,
      page_size: query.page_size || defaultPageSize,
    });
  };

  const handleReset = () => {
    searchForm.resetFields();
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev);
      next.delete('keyword');
      return next;
    });
    setQuery({ page: 1, page_size: defaultPageSize });
  };

  const handleTableChange = (pagination: TablePaginationConfig) => {
    setQuery((prev) => ({
      ...prev,
      page: pagination.current || 1,
      page_size: pagination.pageSize || defaultPageSize,
    }));
  };

  const handleExport = async (format?: string) => {
    try {
      const filters = searchForm.getFieldsValue();
      const blob = await alumniApi.exportData({ ...filters, format });
      const url = window.URL.createObjectURL(blob);
      const link = document.createElement('a');
      const ext = format === 'csv' ? 'csv' : 'xlsx';
      link.href = url;
      link.download = `alumni_export.${ext}`;
      link.click();
      window.URL.revokeObjectURL(url);
      message.success('导出成功');
    } catch (error) {
      const err = error as Error;
      message.error(err.message || '导出失败');
    }
  };

  const handleImportClick = () => fileInputRef.current?.click();

  const handleDownloadTemplate = async () => {
    try {
      const blob = await alumniApi.downloadTemplate();
      const url = window.URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = 'alumni_import_template.xlsx';
      link.click();
      window.URL.revokeObjectURL(url);
      message.success('模板已下载');
    } catch (error) {
      const err = error as Error;
      message.error(err.message || '模板下载失败');
    }
  };

  const handleFileChange = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setImporting(true);
    try {
      const result = await alumniApi.importData(file, importDomainID);
      setImportResult(result);
      setImportModalOpen(true);
      await loadData(query);
    } catch (error) {
      const err = error as Error;
      message.error(err.message || '导入失败');
    } finally {
      setImporting(false);
      if (fileInputRef.current) fileInputRef.current.value = '';
    }
  };

  const exportMenuItems: MenuProps['items'] = [
    { key: 'xlsx', label: '为 Excel (.xlsx)' },
    { key: 'csv', label: '为 CSV (.csv)' },
  ];

  const renderFileSection = (draft: DraftEnrollment, fileType: AlumniFileType) => {
    const files = draft.files.filter((file) => file.file_type === fileType);
    const uploading = editorState.uploadingKey === `${draft.key}-${fileType}`;
    return (
      <Card
        size="small"
        title={
          <Space>
            <Tag color={fileType === 'degree_archive' ? 'blue' : 'green'}>
              {FILE_TYPE_LABELS[fileType]}
            </Tag>
            <span className="text-secondary">
              {files.filter((file) => !draft.removedFileIds.includes(file.id)).length} 个文件
            </span>
          </Space>
        }
        extra={
          <span data-testid={`alumni-file-upload-${fileType}`}>
            <Upload
              accept=".pdf,.doc,.docx,.jpg,.jpeg,.png"
              showUploadList={false}
              beforeUpload={(file) => {
                void editor.upload(draft, fileType, file as File);
                return false;
              }}
              disabled={!draft.id || uploading}
            >
              <Button
                type="link"
                icon={uploading ? <Spin size="small" /> : <FileAddOutlined />}
                disabled={!draft.id || uploading}
              >
                {draft.id ? '上传文件' : '保存后可上传'}
              </Button>
            </Upload>
          </span>
        }
      >
        {files.length === 0 ? (
          <div className="empty-hint">暂无文件</div>
        ) : (
          <Space direction="vertical" style={{ width: '100%' }} size={4}>
            {files.map((file) => {
              const removed = draft.removedFileIds.includes(file.id);
              return (
                <div key={file.id} className="file-row">
                  <span
                    className={
                      removed ? 'file-row__name file-row__name--removed' : 'file-row__name'
                    }
                  >
                    {file.original_name}
                    {file.status === 'draft' ? <Tag color="gold">草稿</Tag> : null}
                    {removed ? <Tag color="red">待移除</Tag> : null}
                  </span>
                  <Space size={4}>
                    <Button
                      type="link"
                      icon={<DownloadOutlined />}
                      disabled={file.status === 'draft' || removed}
                      onClick={() => void editor.download(draft, file)}
                    >
                      下载
                    </Button>
                    {removed ? (
                      <Button type="link" onClick={() => editor.undoRemoveFile(draft, file.id)}>
                        撤销移除
                      </Button>
                    ) : (
                      <Button
                        type="link"
                        danger
                        icon={<DeleteOutlined />}
                        onClick={() => void editor.removeFile(draft, file)}
                      >
                        移除
                      </Button>
                    )}
                  </Space>
                </div>
              );
            })}
          </Space>
        )}
      </Card>
    );
  };

  const renderEnrollmentEditor = (draft: DraftEnrollment, index: number) => {
    const canUpload = Boolean(draft.id);
    const locked = draft.deleted;
    const levelDomains = domainsForTrainingLevel(domains, draft.training_level);
    // 已有学籍的历史类别可能不在当前层次的合法组合内，仍需展示当前值供管理员核对。
    const domainOptions = domains
      .filter(
        (domain) =>
          levelDomains.some((item) => item.id === domain.id) || domain.id === draft.data_domain_id,
      )
      .map((domain) => ({ label: domain.name, value: domain.id }));
    const noDomainForLevel = Boolean(draft.training_level) && !locked && levelDomains.length === 0;
    return (
      <Card
        key={draft.key}
        size="small"
        className={locked ? 'enrollment-editor enrollment-editor--deleted' : 'enrollment-editor'}
        title={
          <Space>
            <span>
              {levelLabel(draft.training_level || undefined)}学籍{' '}
              {draft.id ? '' : <Tag color="green">新增</Tag>}
              {locked ? <Tag color="red">待删除</Tag> : null}
            </span>
            <span className="text-secondary">
              {draft.grade ? `${draft.grade}级` : '年级未填写'}
            </span>
          </Space>
        }
        extra={
          draft.id ? (
            locked ? (
              <Button
                type="link"
                icon={<UndoOutlined />}
                onClick={() => editor.toggleEnrollmentDeleted(draft.key, false)}
                data-testid={`enrollment-undo-delete-${index}`}
              >
                撤销删除
              </Button>
            ) : (
              <Popconfirm
                title="删除这段学籍"
                description="保存全部修改后软删除该段学籍；个人身份、账号、其他学籍和附件都会保留。"
                okText="标记删除"
                cancelText="取消"
                onConfirm={() => editor.toggleEnrollmentDeleted(draft.key, true)}
              >
                <Button
                  type="link"
                  danger
                  icon={<DeleteOutlined />}
                  data-testid={`enrollment-delete-${index}`}
                >
                  删除此段
                </Button>
              </Popconfirm>
            )
          ) : (
            <Button type="link" danger onClick={() => editor.removeEnrollment(draft.key)}>
              移除本次新增
            </Button>
          )
        }
      >
        {locked ? (
          <div className="empty-hint">
            该段学籍已标记删除：保存全部修改后才会生效，取消、关闭或保存失败都不会删除。附件随该段保留，
            但不再出现在查看页、下载和统计中。
          </div>
        ) : null}
        <div className="modal-grid">
          <Form.Item
            label="培养类别"
            required
            validateStatus={
              editorState.fieldErrors[`${draft.key}.data_domain_id`] ? 'error' : undefined
            }
            help={
              editorState.fieldErrors[`${draft.key}.data_domain_id`] ??
              (noDomainForLevel ? '当前权限内没有与所选层次匹配的培养类别' : undefined)
            }
          >
            <Select
              value={draft.data_domain_id}
              disabled={locked}
              onChange={(value) => editor.updateDraft(draft.key, { data_domain_id: value })}
              options={domainOptions}
              data-testid={`enrollment-domain-${index}`}
            />
          </Form.Item>
          <Form.Item
            label="培养层次"
            required
            validateStatus={
              editorState.fieldErrors[`${draft.key}.training_level`] ? 'error' : undefined
            }
            help={editorState.fieldErrors[`${draft.key}.training_level`]}
          >
            <Select
              value={draft.training_level || undefined}
              disabled={locked}
              onChange={(value: TrainingLevel) => editor.changeLevel(draft, value)}
              options={
                draft.id
                  ? Object.entries(TRAINING_LEVEL_LABELS).map(([value, label]) => ({
                      value,
                      label,
                    }))
                  : EXPLICIT_TRAINING_LEVELS.map((value) => ({
                      value,
                      label: TRAINING_LEVEL_LABELS[value],
                    }))
              }
              data-testid={`enrollment-level-${index}`}
            />
          </Form.Item>
          <Form.Item
            label="年级"
            required
            validateStatus={editorState.fieldErrors[`${draft.key}.grade`] ? 'error' : undefined}
            help={editorState.fieldErrors[`${draft.key}.grade`]}
          >
            <Input
              value={draft.grade}
              maxLength={50}
              disabled={locked}
              onChange={(event) => editor.updateDraft(draft.key, { grade: event.target.value })}
              data-testid={`enrollment-grade-${index}`}
            />
          </Form.Item>
          <Form.Item label="班级">
            <Input
              value={draft.class_name || ''}
              maxLength={100}
              disabled={locked}
              onChange={(event) =>
                editor.updateDraft(draft.key, { class_name: event.target.value })
              }
            />
          </Form.Item>
          <Form.Item label="届数">
            <Input
              value={draft.cohort || ''}
              maxLength={50}
              disabled={locked}
              onChange={(event) => editor.updateDraft(draft.key, { cohort: event.target.value })}
            />
          </Form.Item>
          <Form.Item label="专业">
            <Input
              value={draft.major || ''}
              maxLength={100}
              disabled={locked}
              onChange={(event) => editor.updateDraft(draft.key, { major: event.target.value })}
            />
          </Form.Item>
          <Form.Item label="培养方式">
            <Select
              allowClear
              value={draft.training_mode}
              disabled={locked}
              onChange={(value) => editor.updateDraft(draft.key, { training_mode: value })}
              options={trainingModeOptions.map((value) => ({ label: value, value }))}
            />
          </Form.Item>
          <Form.Item label="辅导员">
            <Input
              value={draft.counselor || ''}
              maxLength={100}
              disabled={locked}
              onChange={(event) => editor.updateDraft(draft.key, { counselor: event.target.value })}
            />
          </Form.Item>
          <Form.Item label="导师">
            <Input
              value={draft.mentor || ''}
              maxLength={100}
              disabled={locked}
              onChange={(event) => editor.updateDraft(draft.key, { mentor: event.target.value })}
            />
          </Form.Item>
        </div>
        <Form.Item label="管理员备注">
          <Input.TextArea
            rows={2}
            value={draft.remark || ''}
            disabled={locked}
            onChange={(event) => editor.updateDraft(draft.key, { remark: event.target.value })}
          />
        </Form.Item>
        {filesManageable && !locked ? (
          <>
            <h4>学位档案与学籍档案</h4>
            {!canUpload && (
              <div className="empty-hint">保存该段学籍后可上传档案文件，草稿在保存前不会生效。</div>
            )}
            <Space direction="vertical" style={{ width: '100%' }} size="small">
              {renderFileSection(draft, 'degree_archive')}
              {renderFileSection(draft, 'academic_record')}
            </Space>
          </>
        ) : null}
      </Card>
    );
  };

  return (
    <>
      <PageHeader
        title="校友管理"
        description="管理员维护可管理范围内的个人主档案与多段学籍"
        extra={
          <Button type="primary" icon={<PlusOutlined />} onClick={() => void editor.create()}>
            新增校友
          </Button>
        }
      />
      <Card className="tool-card">
        <Form form={searchForm} layout="inline" onFinish={handleSearch} className="search-form">
          <Form.Item name="keyword">
            <Input allowClear placeholder="姓名、单位、导师" />
          </Form.Item>
          <Form.Item name="grade">
            <Input allowClear placeholder="年级" />
          </Form.Item>
          <Form.Item name="class_name">
            <Input allowClear placeholder="班级" />
          </Form.Item>
          <Form.Item name="cohort">
            <Input allowClear placeholder="届数" />
          </Form.Item>
          <Form.Item name="major">
            <Input allowClear placeholder="专业" />
          </Form.Item>
          <Form.Item name="training_level">
            <Select
              allowClear
              placeholder="培养层次"
              style={{ width: 120 }}
              options={Object.entries(TRAINING_LEVEL_LABELS).map(([value, label]) => ({
                value,
                label,
              }))}
            />
          </Form.Item>
          <Form.Item name="industry">
            <Select
              allowClear
              placeholder="行业"
              options={industryOptions.map((value) => ({ label: value, value }))}
            />
          </Form.Item>
          <Form.Item name="data_domain_id">
            <Select
              allowClear
              placeholder="培养类别"
              options={domains.map((domain) => ({ label: domain.name, value: domain.id }))}
            />
          </Form.Item>
          <Space>
            <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>
              查询
            </Button>
            <Button icon={<UndoOutlined />} onClick={handleReset}>
              重置
            </Button>
            <Select
              value={importDomainID}
              onChange={setImportDomainID}
              allowClear
              placeholder="导入目标培养类别"
              style={{ width: 170 }}
              options={domains.map((domain) => ({ label: domain.name, value: domain.id }))}
            />
            <Button icon={<UploadOutlined />} loading={importing} onClick={handleImportClick}>
              导入 Excel
            </Button>
            <Button icon={<FileTextOutlined />} onClick={handleDownloadTemplate}>
              导出模板
            </Button>
            <input
              ref={fileInputRef}
              type="file"
              accept=".xlsx,.csv"
              style={{ display: 'none' }}
              onChange={handleFileChange}
            />
            <Dropdown menu={{ items: exportMenuItems, onClick: ({ key }) => handleExport(key) }}>
              <Button icon={<DownloadOutlined />}>导出</Button>
            </Dropdown>
          </Space>
        </Form>
      </Card>
      <Card className="tool-card">
        <Table<AlumniListItem>
          rowKey="id"
          loading={loading}
          columns={columns}
          dataSource={items}
          scroll={{ x: 1200 }}
          pagination={{
            current: query.page,
            pageSize: query.page_size,
            total,
            showSizeChanger: true,
            showTotal: (value) => `共 ${value} 条`,
          }}
          onChange={handleTableChange}
        />
      </Card>
      <Modal
        title={editorState.editing ? '编辑校友' : '新增校友'}
        open={editorState.modalOpen}
        onCancel={() => void editor.discard()}
        onOk={() => void handleSave()}
        okText="保存全部修改"
        cancelText="取消"
        confirmLoading={editorState.saving}
        okButtonProps={{ disabled: editorState.needsVerification }}
        width={980}
        destroyOnClose
        maskClosable={false}
      >
        <Spin spinning={editorState.loading}>
          {editorState.needsVerification ? (
            <Alert
              type="warning"
              showIcon
              message="上次保存结果未确认"
              description={
                editorState.editing
                  ? '保存请求超时，服务端可能已经提交。请重新加载核对后再保存，避免重复提交。'
                  : '保存请求超时，服务端可能已经建档。请先关闭并到列表核对，确认不存在后再重新新增。'
              }
              action={
                editorState.editing ? (
                  <Button size="small" onClick={handleReloadAfterTimeout}>
                    重新加载
                  </Button>
                ) : null
              }
              style={{ marginBottom: 12 }}
              data-testid="alumni-save-uncertain"
            />
          ) : null}
          {Object.keys(editorState.fieldErrors).length > 0 && (
            <Alert
              type="error"
              showIcon
              message="请检查以下内容"
              description="必填字段未填写或培养层次无效。"
              style={{ marginBottom: 12 }}
            />
          )}
          <Tabs
            activeKey={editorState.activeTab}
            onChange={(key) => editor.setActiveTab(key as EditorTab)}
            items={[
              {
                key: 'personal',
                label: '个人信息',
                children: (
                  <Form form={personalForm} layout="vertical" className="modal-grid">
                    <Form.Item
                      label="姓名"
                      name="name"
                      rules={[{ required: true, message: '请输入姓名' }]}
                      validateStatus={editorState.fieldErrors.name ? 'error' : undefined}
                      help={editorState.fieldErrors.name}
                    >
                      <Input data-testid="alumni-name-input" maxLength={100} />
                    </Form.Item>
                    <Form.Item label="性别" name="gender">
                      <Select
                        allowClear
                        options={genderOptions.map((value) => ({ label: value, value }))}
                      />
                    </Form.Item>
                    {sensitiveReadable ? (
                      <Form.Item label="手机号" name="mobile">
                        <Input maxLength={30} />
                      </Form.Item>
                    ) : null}
                    {sensitiveReadable ? (
                      <Form.Item label="邮箱" name="email">
                        <Input maxLength={255} />
                      </Form.Item>
                    ) : null}
                    <Form.Item label="行业" name="industry">
                      <Select
                        allowClear
                        options={industryOptions.map((value) => ({ label: value, value }))}
                      />
                    </Form.Item>
                    {sensitiveReadable ? (
                      <Form.Item label="工作单位" name="work_unit">
                        <Input maxLength={255} />
                      </Form.Item>
                    ) : null}
                    {sensitiveReadable ? (
                      <Form.Item label="职务" name="position">
                        <Input maxLength={100} />
                      </Form.Item>
                    ) : null}
                    {sensitiveReadable ? (
                      <Form.Item
                        label="通讯地址"
                        name="mailing_address"
                        className="modal-grid-wide"
                      >
                        <Input.TextArea rows={2} maxLength={255} showCount />
                      </Form.Item>
                    ) : null}
                    <div className="modal-grid-wide empty-hint">
                      个人信息由本人共用一份；修改一次即可同步到全部学籍。联系方式变化不会自动改变登录账号。
                    </div>
                  </Form>
                ),
              },
              {
                key: 'records',
                label: '学籍与档案',
                children: (
                  <div className="enrollment-editor-list">
                    {editorState.fieldErrors['enrollments.required'] ? (
                      <Alert
                        type="error"
                        showIcon
                        message={editorState.fieldErrors['enrollments.required']}
                        data-testid="enrollment-required-error"
                      />
                    ) : null}
                    {editorState.drafts.map((draft, index) => renderEnrollmentEditor(draft, index))}
                    <Button
                      type="dashed"
                      icon={<PlusOutlined />}
                      onClick={() => editor.addEnrollment()}
                      block
                    >
                      添加一段学籍
                    </Button>
                    <div className="empty-hint">
                      同一校友可添加多段本科、硕士或博士学籍；已有学籍可标记删除，保存全部修改后才生效，
                      至少保留一段有效学籍。未提交的学籍不会被删除。
                    </div>
                  </div>
                ),
              },
            ]}
          />
        </Spin>
      </Modal>
      <Modal
        title="导入结果"
        open={importModalOpen}
        onCancel={() => setImportModalOpen(false)}
        footer={
          <Button type="primary" onClick={() => setImportModalOpen(false)}>
            确定
          </Button>
        }
        destroyOnClose
      >
        {importResult && (
          <div>
            <p>
              共解析 <strong>{importResult.total}</strong> 条记录，成功导入{' '}
              <strong>{importResult.success}</strong> 条
            </p>
            {importResult.errors.length > 0 ? (
              <Table
                dataSource={importResult.errors}
                rowKey="row"
                size="small"
                pagination={false}
                columns={[
                  { title: '行号', dataIndex: 'row', width: 70 },
                  { title: '姓名', dataIndex: 'name', width: 100 },
                  { title: '错误原因', dataIndex: 'message' },
                ]}
                style={{ marginTop: 12 }}
              />
            ) : (
              <p style={{ color: '#52c41a', marginTop: 8 }}>全部导入成功，无错误记录</p>
            )}
          </div>
        )}
      </Modal>
    </>
  );
}
