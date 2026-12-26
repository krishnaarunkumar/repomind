import { PanelLeftClose, PanelLeftOpen, type LucideIcon } from 'lucide-react';
import { cn } from 'cn';
import { NavLink } from 'react-router-dom';
import { useApp } from '@/AppContext';
import { BrandMark } from '@/components/Icon';
import { Button } from '@/components/ui/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { repositoriesItem, repositoryItems } from './navigation';

function Item({ to, label, icon: Icon, collapsed, end }: { to: string; label: string; icon: LucideIcon; collapsed: boolean; end?: boolean }) {
  const link = (
    <NavLink
      to={to}
      end={end}
      aria-label={collapsed ? label : undefined}
      className={({ isActive }) =>
        cn(
          'flex h-8 items-center gap-2.5 rounded-md px-2.5 text-[13px] font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground',
          isActive && 'bg-accent text-foreground',
          collapsed && 'justify-center px-0',
        )
      }
    >
      <Icon className="size-4 shrink-0" aria-hidden />
      {!collapsed && <span className="truncate">{label}</span>}
    </NavLink>
  );
  if (!collapsed) return link;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{link}</TooltipTrigger>
      <TooltipContent side="right">{label}</TooltipContent>
    </Tooltip>
  );
}

export function Sidebar({ collapsed, onToggle }: { collapsed: boolean; onToggle: () => void }) {
  const { selectedRepo } = useApp();
  return (
    <aside
      className={cn(
        'sticky top-0 flex h-dvh shrink-0 flex-col border-r bg-sidebar transition-[width] duration-150',
        collapsed ? 'w-14' : 'w-58',
      )}
    >
      <div className={cn('flex h-13 items-center gap-2.5 border-b px-3.5', collapsed && 'justify-center px-0')}>
        <BrandMark size={24} />
        {!collapsed && <span className="text-sm font-semibold tracking-tight">RepoMind</span>}
      </div>
      <nav className="flex flex-1 flex-col gap-0.5 overflow-y-auto p-2" aria-label="Main">
        <Item {...repositoriesItem} collapsed={collapsed} end />
        {selectedRepo && (
          <>
            {collapsed ? (
              <div className="my-2 border-t" />
            ) : (
              <div className="mt-4 mb-1 truncate px-2.5 text-[11px] font-medium text-muted-foreground" title={selectedRepo.name}>
                {selectedRepo.name}
              </div>
            )}
            {repositoryItems.map((item) => (
              <Item key={item.segment} to={item.to(selectedRepo.id)} label={item.label} icon={item.icon} collapsed={collapsed} />
            ))}
          </>
        )}
      </nav>
      <div className={cn('border-t p-2', collapsed && 'flex justify-center')}>
        <Button variant="ghost" size="sm" onClick={onToggle} aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'} className="text-muted-foreground">
          {collapsed ? <PanelLeftOpen /> : <PanelLeftClose />}
          {!collapsed && 'Collapse'}
        </Button>
      </div>
    </aside>
  );
}
