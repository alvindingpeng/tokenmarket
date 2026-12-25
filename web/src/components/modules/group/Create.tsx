import { lazy, Suspense } from 'react';
import { Loader2 } from 'lucide-react';
import {
    MorphingDialogDescription,
    useMorphingDialog,
} from '@/components/ui/morphing-dialog';
import { useCreateGroup } from '@/api/group';
import { useTranslations } from 'use-intl';
import { toast } from 'sonner';

const GroupEditor = lazy(() => import('./Editor').then((m) => ({ default: m.GroupEditor })));

export function CreateDialogContent() {
    const { setIsOpen } = useMorphingDialog();
    const createGroup = useCreateGroup();
    const t = useTranslations('group');

    return (
        <div className="w-screen max-w-full md:max-w-4xl h-[calc(100dvh-2rem)] min-h-0 flex flex-col">
            <MorphingDialogDescription className="flex-1 min-h-0 overflow-hidden">
                <Suspense
                    fallback={
                        <div className="flex h-full items-center justify-center text-muted-foreground">
                            <Loader2 className="size-5 animate-spin" />
                        </div>
                    }
                >
                    <GroupEditor
                        submitText={t('create.submit')}
                        submittingText={t('create.submitting')}
                        isSubmitting={createGroup.isPending}
                        onCancel={() => setIsOpen(false)}
                        onSubmit={({ name, mode, relay_config, members }) => {
                            createGroup.mutate(
                                {
                                    name,
                                    mode,
                                    relay_config,
                                    items: members.map((member) => ({ channel_grant_id: member.channel_grant_id })),
                                },
                                {
                                    onSuccess: () => setIsOpen(false),
                                    onError: (error) => toast.error(t('toast.createFailed'), { description: error.message }),
                                }
                            );
                        }}
                    />
                </Suspense>
            </MorphingDialogDescription>
        </div>
    );
}
