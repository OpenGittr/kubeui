import { useState, useRef, useEffect, useLayoutEffect } from 'react';
import { createPortal } from 'react-dom';
import { MoreVertical } from 'lucide-react';

export interface ActionMenuItem {
  label: string;
  icon?: React.ReactNode;
  onClick: () => void;
  variant?: 'default' | 'danger';
  disabled?: boolean;
  title?: string;
}

const BUTTON_GAP = 4;
const VIEWPORT_MARGIN = 8;

interface ActionMenuProps {
  items: ActionMenuItem[];
}

export function ActionMenu({ items }: ActionMenuProps) {
  const [open, setOpen] = useState(false);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    function handleClickOutside(event: MouseEvent) {
      if (
        menuRef.current && !menuRef.current.contains(event.target as Node) &&
        buttonRef.current && !buttonRef.current.contains(event.target as Node)
      ) {
        setOpen(false);
      }
    }
    document.addEventListener('mousedown', handleClickOutside);
    return () => document.removeEventListener('mousedown', handleClickOutside);
  }, []);

  // Place the menu before paint: below the button when it fits, otherwise on
  // whichever side has more room, scrolling if even that side is too short.
  useLayoutEffect(() => {
    const button = buttonRef.current;
    const menu = menuRef.current;
    if (!open || !button || !menu) return;

    menu.style.maxHeight = '';
    const rect = button.getBoundingClientRect();
    const height = menu.offsetHeight;
    const below = window.innerHeight - rect.bottom - BUTTON_GAP - VIEWPORT_MARGIN;
    const above = rect.top - BUTTON_GAP - VIEWPORT_MARGIN;
    const openUp = height > below && above > below;
    const shown = Math.min(height, Math.max(openUp ? above : below, 0));

    menu.style.maxHeight = `${shown}px`;
    menu.style.top = `${openUp ? rect.top - BUTTON_GAP - shown : rect.bottom + BUTTON_GAP}px`;
    menu.style.left = `${Math.max(VIEWPORT_MARGIN, rect.right - menu.offsetWidth)}px`;
  }, [open, items.length]);

  // The menu is fixed to the viewport, so it would drift away from its row.
  useEffect(() => {
    if (!open) return;
    const close = (event: Event) => {
      if (event.target instanceof Node && menuRef.current?.contains(event.target)) return;
      setOpen(false);
    };
    window.addEventListener('scroll', close, true);
    window.addEventListener('resize', close);
    return () => {
      window.removeEventListener('scroll', close, true);
      window.removeEventListener('resize', close);
    };
  }, [open]);

  const handleToggle = (e: React.MouseEvent) => {
    e.stopPropagation();
    setOpen(!open);
  };

  return (
    <>
      <button
        ref={buttonRef}
        onClick={handleToggle}
        className="p-1.5 text-gray-400 hover:text-gray-600 hover:bg-gray-100 rounded"
      >
        <MoreVertical className="w-4 h-4" />
      </button>

      {open && createPortal(
        <div
          ref={menuRef}
          className="fixed w-40 overflow-y-auto bg-white rounded-lg shadow-lg border border-gray-200 py-1 z-[100]"
        >
          {items.map((item, idx) => (
            <button
              key={idx}
              disabled={item.disabled}
              title={item.title}
              onClick={(e) => {
                e.stopPropagation();
                if (!item.disabled) {
                  item.onClick();
                  setOpen(false);
                }
              }}
              className={`w-full flex items-center gap-2 px-3 py-2 text-sm text-left ${
                item.disabled
                  ? 'text-gray-300 cursor-not-allowed'
                  : item.variant === 'danger'
                    ? 'text-red-600 hover:bg-red-50'
                    : 'text-gray-700 hover:bg-gray-50'
              }`}
            >
              {item.icon}
              {item.label}
            </button>
          ))}
        </div>,
        document.body
      )}
    </>
  );
}
