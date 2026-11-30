import { FlatList, Pressable, RefreshControl, Text, useWindowDimensions, View } from 'react-native';
import { Ionicons } from '@expo/vector-icons';
import { SafeAreaView } from 'react-native-safe-area-context';
import { LockedBlock, NoFollowsBlock, SkippedBlock } from '@/components/board/BoardBlocks';
import { PostCard, capsText } from '@/components/board/PostCard';
import { useBoard } from '@/components/board/useBoard';
import { STATUS_MESSAGES, StatusMessage } from '@/components/today/StatusMessage';
import { AppText } from '@/components/ui/AppText';
import { TextButton } from '@/components/ui/TextButton';
import type { BoardDay, Card } from '@/lib/api/board';
import { usePhotoReload } from '@/lib/api/usePhotoReload';
import { OVERLINE } from '@/lib/board/text';
import { color, radius, space } from '@/lib/theme/tokens';
import { dateLine } from '@/lib/wheel/format';
import { useOpenPerson } from '@/lib/people/openPerson';

/** The search field under the title. */
const SEARCH_HEIGHT = 40;

type Row =
  | { kind: 'heading'; key: string; text: string }
  | { kind: 'pair'; key: string; cards: [Card, Card | null] };

/**
 * The server's days as one flat list: a heading for every day but the day in play (the page's
 * overline names it), then the cards two to a row in the order sent. The server now sends the day
 * in play only, so no heading shows. The headings stay for an older server that still sends more.
 */
function toRows(days: BoardDay[]): Row[] {
  const rows: Row[] = [];
  for (const day of days) {
    if (day.label !== 'today') {
      rows.push({
        kind: 'heading',
        key: `h-${day.local_date}`,
        text: day.label === 'yesterday' ? 'Yesterday' : dateLine(day.local_date),
      });
    }
    for (let i = 0; i < day.cards.length; i += 2) {
      rows.push({ kind: 'pair', key: `p-${day.local_date}-${day.cards[i].entry_id}`, cards: [day.cards[i], day.cards[i + 1] ?? null] });
    }
  }
  return rows;
}

/** A quiet centred line: loading, and the list's footer. */
function QuietLine({ children }: { children: string }) {
  return (
    <View style={{ paddingVertical: space.md, alignItems: 'center' }}>
      <AppText role="label" tone="muted" accessibilityLiveRegion="polite">
        {children}
      </AppText>
    </View>
  );
}

export type BoardScreenProps = {
  onFindPeople: () => void;
  onOpenCard: (card: Card) => void;
  onLog: () => void;
  onSpin: () => void;
};

/**
 * The Board tab (05-UI-SPEC section 3 with the follow wording of 05-FOLLOW-OVERRIDES, the
 * developer's pictures 08 and 09). A fixed header ('Board', a search field that opens Search, and
 * the day in play under them as the first day heading; the bell lives on the Spin page only, 2026-10-16), then what the server says: no follows (a prompt and 'Find people'), locked
 * (the locked card over grey tiles), skipped, or unlocked (the two-column grid). The Board shows
 * only the day in play, never earlier days (developer, 2026-11-27). Its posts show once you posted
 * that day, yours too. Locked and skipped show their block with nothing under it. Earlier posts are
 * on each person's page. Plain light cards, nothing blurs or fades. The list pulls to refresh and
 * reloads on every focus. It still asks for a next page when the server sends one; it sends none now.
 */
export function BoardScreen({ onFindPeople, onOpenCard, onLog, onSpin }: BoardScreenProps) {
  const openPerson = useOpenPerson();
  const { width } = useWindowDimensions();
  const load = useBoard();
  // A photo that will not load (its link may have run out) reads the first page again, quietly,
  // once that page is 20 minutes old: before then no link on it has run out.
  const onPhotoError = usePhotoReload(load.reload, load.stale);
  const board = load.board;
  const columnWidth = Math.floor((width - 2 * space.lg - space.md) / 2);

  const header = (
    <View style={{ paddingHorizontal: space.lg, paddingTop: space.sm }}>
      <View accessible accessibilityRole="header" accessibilityLabel="Board">
        <AppText role="title">Board</AppText>
      </View>
      {/* A search field to tap, like Instagram's, in place of the small icon (developer, 2026-10-18). */}
      <Pressable
        onPress={onFindPeople}
        accessibilityRole="search"
        accessibilityLabel="Search"
        accessibilityHint="Opens search for people."
        style={{
          marginTop: space.sm,
          height: SEARCH_HEIGHT,
          borderRadius: radius.md,
          backgroundColor: color.secondary,
          paddingHorizontal: space.md,
          flexDirection: 'row',
          alignItems: 'center',
        }}
      >
        <Ionicons name="search-outline" size={18} color={color.ink} />
        <View style={{ marginLeft: space.sm }}>
          <AppText role="body" tone="muted">
            Search
          </AppText>
        </View>
      </Pressable>
      {/* The day in play, as the first of the day headings (developer, 2026-10-18: under the title).
          None before you follow anyone: there is no day to show yet. */}
      {board?.state === 'no_follows' ? null : (
        <Text accessibilityRole="header" style={{ ...capsText, color: color.muted, minHeight: capsText.lineHeight, marginTop: space.md }}>
          {board ? OVERLINE : ''}
        </Text>
      )}
    </View>
  );

  function renderRow({ item }: { item: Row }) {
    if (item.kind === 'heading') {
      return (
        <View style={{ paddingHorizontal: space.lg, marginTop: space.sm, marginBottom: space.sm + space.xs }}>
          <Text accessibilityRole="header" style={{ ...capsText, color: color.muted }}>
            {item.text}
          </Text>
        </View>
      );
    }
    const [a, b] = item.cards;
    return (
      <View style={{ paddingHorizontal: space.lg, marginBottom: space.lg, flexDirection: 'row', justifyContent: 'space-between' }}>
        <PostCard card={a} width={columnWidth} onPress={() => onOpenCard(a)} onOpenPerson={openPerson} onPhotoError={onPhotoError} />
        {b ? (
          <PostCard card={b} width={columnWidth} onPress={() => onOpenCard(b)} onOpenPerson={openPerson} onPhotoError={onPhotoError} />
        ) : (
          <View style={{ width: columnWidth }} />
        )}
      </View>
    );
  }

  let body;
  if (load.status === 'loading' || board === null) {
    body =
      load.status === 'offline' ? (
        <View style={{ paddingHorizontal: space.lg, marginTop: space.xl }}>
          <StatusMessage kind={load.failure} onRetry={load.retry} />
        </View>
      ) : (
        <View style={{ marginTop: space.xl }}>
          <QuietLine>Loading the Board.</QuietLine>
        </View>
      );
  } else if (load.status === 'offline') {
    body = (
      <View style={{ paddingHorizontal: space.lg, marginTop: space.xl }}>
        <StatusMessage kind={load.failure} onRetry={load.retry} />
      </View>
    );
  } else {
    const listHeader =
      board.state === 'locked' && board.locked ? (
        <View style={{ paddingHorizontal: space.lg, marginBottom: board.days.length > 0 ? space.md : 0 }}>
          <LockedBlock locked={board.locked} columnWidth={columnWidth} onLog={onLog} onSpin={onSpin} />
        </View>
      ) : board.state === 'skipped' ? (
        <View style={{ paddingHorizontal: space.lg, marginBottom: space.md }}>
          <SkippedBlock onGoToSpin={onSpin} />
        </View>
      ) : null;

    const footer = load.loadingMore ? (
      <QuietLine>Loading more.</QuietLine>
    ) : load.moreFailed ? (
      <View style={{ paddingHorizontal: space.lg, paddingVertical: space.md, alignItems: 'center' }}>
        <AppText role="label" accessibilityLiveRegion="polite">
          {STATUS_MESSAGES.network}
        </AppText>
        <View style={{ marginTop: space.sm }}>
          <TextButton label="Try again" onPress={load.loadMore} />
        </View>
      </View>
    ) : null;

    const empty =
      board.state === 'unlocked' ? (
        <View style={{ marginTop: space.xl }}>
          <QuietLine>Nothing here yet.</QuietLine>
        </View>
      ) : null;

    body =
      board.state === 'no_follows' ? (
        // Nothing to list yet: the one block sits in the middle of the page.
        <View style={{ flex: 1, justifyContent: 'center', paddingHorizontal: space.lg, paddingBottom: space.xxl }}>
          <NoFollowsBlock onFindPeople={onFindPeople} />
        </View>
      ) : (
        <FlatList
          style={{ flex: 1 }}
          data={toRows(board.days)}
          keyExtractor={(row) => row.key}
          renderItem={renderRow}
          ListHeaderComponent={listHeader}
          ListEmptyComponent={empty}
          ListFooterComponent={footer}
          onEndReached={load.loadMore}
          onEndReachedThreshold={0.5}
          refreshControl={<RefreshControl refreshing={load.refreshing} onRefresh={load.refresh} tintColor={color.muted} />}
          contentContainerStyle={{ paddingTop: space.md, paddingBottom: space.xl }}
        />
      );
  }

  return (
    <SafeAreaView edges={['top', 'left', 'right']} style={{ flex: 1, backgroundColor: color.dominant }}>
      {header}
      {body}
    </SafeAreaView>
  );
}
