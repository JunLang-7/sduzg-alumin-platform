import { useMemo, useRef, useSyncExternalStore } from 'react';
import { message } from 'antd';
import { alumniApi } from '../../api/alumni';
import type { DataDomain } from '../../types/auth';
import type { AlumniEditorContext, EditorNoticeType } from './alumniEditor';
import { AlumniEditorController } from './alumniEditor';

interface UseAlumniEditorOptions {
  domains: DataDomain[];
  filesManageable: boolean;
  /** 保存成功后刷新列表；页面只提供回调，不接触草稿生命周期。 */
  onSaved?: () => void | Promise<void>;
}

function showNotice(type: EditorNoticeType, text: string) {
  if (type === 'success') {
    message.success(text);
    return;
  }
  if (type === 'error') {
    message.error(text);
    return;
  }
  message.info(text);
}

/**
 * 把校友编辑器接到 React：控制器只创建一次，权限等上下文每次操作时从最新渲染读取。
 */
export function useAlumniEditor({ domains, filesManageable, onSaved }: UseAlumniEditorOptions) {
  const contextRef = useRef<AlumniEditorContext>({ domains, filesManageable });
  const onSavedRef = useRef(onSaved);
  contextRef.current = { domains, filesManageable };
  onSavedRef.current = onSaved;

  const controller = useMemo(
    () =>
      new AlumniEditorController({
        api: alumniApi,
        getContext: () => contextRef.current,
        notice: showNotice,
        onSaved: () => onSavedRef.current?.(),
      }),
    [],
  );

  const state = useSyncExternalStore(controller.subscribe, controller.getSnapshot);
  return { editor: controller, state };
}
