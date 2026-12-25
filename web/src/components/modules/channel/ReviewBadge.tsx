import { useTranslations } from 'use-intl';
import type { ChannelReviewStatus } from '@/api/channel';
import { reviewBadgeKey, reviewBadgeTone } from './reviewBadge';

// ReviewBadge 审核状态徽章: 单独拆出避免 Card.tsx 静态引入整份 Review 队列。
export function ReviewBadge({ status }: { status: ChannelReviewStatus }) {
    const t = useTranslations('channel.review');
    return (
        <span className={`inline-flex shrink-0 items-center rounded-md px-1.5 py-0.5 text-[10px] font-medium ${reviewBadgeTone(status)}`}>
            {t(reviewBadgeKey(status))}
        </span>
    );
}
