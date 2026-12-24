// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { useLibraryImages } from '../hooks';
import type { LibraryImage } from '../types';
import { ImagePickerDialog } from './ImagePickerDialog';

vi.mock('../hooks', () => ({ useLibraryImages: vi.fn() }));

/** library 构造图片库状态；未覆盖的能力不参与断言。 */
const library = (/* patch 覆盖默认状态。 */ patch: Partial<ReturnType<typeof useLibraryImages>>): ReturnType<typeof useLibraryImages> => ({ images: [], loading: false, busy: false, error: '', reload: vi.fn(), upload: vi.fn(), remove: vi.fn(), removeMany: vi.fn(), ...patch });

describe('ImagePickerDialog', /* 验证未读到列表时不会清空原有选择。 */ () => {
  afterEach(/* 卸载渲染树。 */ () => cleanup());

  test('列表加载中或读取失败时禁止确认，读到后原样返回初始选择', /* 覆盖三种列表状态。 */ () => {
    // onConfirm 记录确认结果。
    const onConfirm = vi.fn();
    // dialog 是带初始选择的弹窗。
    const dialog = <ImagePickerDialog open maxSelect={3} initialSelected={[7]} onClose={vi.fn()} onConfirm={onConfirm} />;
    // confirmButton 读取确认按钮。
    const confirmButton = (): HTMLButtonElement => screen.getByText('确认选择') as HTMLButtonElement;
    vi.mocked(useLibraryImages).mockReturnValue(library({ loading: true }));
    // view 是渲染结果，用于切换列表状态。
    const view = render(dialog);
    expect(confirmButton().disabled).toBe(true);
    vi.mocked(useLibraryImages).mockReturnValue(library({ error: '读取失败' }));
    view.rerender(<ImagePickerDialog open maxSelect={3} initialSelected={[7]} onClose={vi.fn()} onConfirm={onConfirm} />);
    expect(confirmButton().disabled).toBe(true);
    // image 是已读到的图片。
    const image = { id: 7, filename: 'a.png', sizeBytes: 1, createdAt: '' } as unknown as LibraryImage;
    vi.mocked(useLibraryImages).mockReturnValue(library({ images: [image] }));
    view.rerender(<ImagePickerDialog open maxSelect={3} initialSelected={[7]} onClose={vi.fn()} onConfirm={onConfirm} />);
    fireEvent.click(confirmButton());
    expect(onConfirm).toHaveBeenCalledWith([image]);
  });
});
