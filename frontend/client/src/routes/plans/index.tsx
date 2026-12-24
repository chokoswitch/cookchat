import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createValidator } from "@bufbuild/protovalidate";
import { useMutation } from "@connectrpc/connect-query";
import {
  deletePlan,
  PlanSnippetSchema,
  type PlanSnippetValid,
} from "@cookchat/frontend-api";
import { Button } from "@heroui/react";
import { Temporal } from "@js-temporal/polyfill";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ClientOnly,
  createFileRoute,
  Link as RouterLink,
  useHydrated,
  useNavigate,
} from "@tanstack/react-router";
import { useCallback, useMemo, useState } from "react";
import { FaArrowLeft, FaArrowRight, FaEdit, FaTrash } from "react-icons/fa";
import { useSwipeable } from "react-swipeable";
import { twMerge } from "tailwind-merge";

import { useFrontendQueries } from "../../hooks/rpc";
import { m } from "../../paraglide/messages";
import { getLocale } from "../../paraglide/runtime";
import { enableEditPlan } from "../../stores";

import { hasPendingRecipeImages, PlanRecipeImage } from "./-PlanRecipeImage";

const validator = createValidator();
const EMPTY_RECIPE_IMAGE_IDS: ReadonlySet<string> = new Set();

export const Route = createFileRoute("/plans/")({
  component: Page,
});

function PlanSnippet({
  plan,
  invalidatePlans,
  failedRecipeImageIds,
  onRecipeImageError,
}: {
  plan: PlanSnippetValid;
  invalidatePlans: () => void;
  failedRecipeImageIds: ReadonlySet<string>;
  onRecipeImageError: (recipeId: string) => void;
}) {
  const navigate = useNavigate();

  const doDeletePlan = useMutation(deletePlan, {
    onSuccess: () => {
      invalidatePlans();
    },
  });

  const onDeleteClick = useCallback(
    (e: React.MouseEvent) => {
      doDeletePlan.mutate({ planId: plan.id });
      e.preventDefault();
      e.stopPropagation();
    },
    [doDeletePlan, plan.id],
  );

  const onEditClick = useCallback(
    (e: React.MouseEvent) => {
      enableEditPlan(plan.id, plan.recipes);
      void navigate({
        to: "/plans/$id/edit",
        params: { id: plan.id },
      });
      e.preventDefault();
      e.stopPropagation();
    },
    [navigate, plan],
  );

  return (
    <RouterLink to="/plans/$id" params={{ id: plan.id }}>
      <div className="p-4 border bg-white border-yellow-400 text-black rounded-2xl">
        <div className="flex gap-4 justify-between items-center mb-2">
          <h3 className="mt-0 font-light">
            {m.global_date_only({
              val: timestampDate(plan.date),
            })}
          </h3>
          <div className="flex gap-4">
            <FaEdit
              className="fill-yellow-400 cursor-pointer"
              onClick={onEditClick}
            />
            <FaTrash
              className="fill-yellow-400 cursor-pointer"
              onClick={onDeleteClick}
            />
          </div>
        </div>
        <div className="flex flex-col gap-4">
          {plan.recipes[0] && (
            <div className="block text-center p-2 border border-gray-200 bg-gray-100 rounded-xl">
              <PlanRecipeImage
                className="mt-0 mb-2 rounded-lg w-full h-40 object-cover"
                imageUrl={plan.recipes[0].imageUrl}
                title={plan.recipes[0].title}
                loadingLabel={m.plan_image_generating()}
                hasLoadError={failedRecipeImageIds.has(plan.recipes[0].id)}
                onLoadError={() => onRecipeImageError(plan.recipes[0].id)}
              />
              <h5 className="text-base text-gray-600">
                {plan.recipes[0].title}
              </h5>
            </div>
          )}
          {plan.recipes.length > 1 && (
            <div className="grid grid-cols-2 gap-4">
              {plan.recipes.slice(1).map((recipe) => (
                <div
                  key={recipe.id}
                  className="block text-center p-2 border border-gray-200 bg-gray-100 rounded-xl"
                >
                  <PlanRecipeImage
                    className="mt-0 mb-2 rounded-lg w-full h-28 object-cover"
                    imageUrl={recipe.imageUrl}
                    title={recipe.title}
                    loadingLabel={m.plan_image_generating()}
                    hasLoadError={failedRecipeImageIds.has(recipe.id)}
                    onLoadError={() => onRecipeImageError(recipe.id)}
                  />
                  <h5 className="text-sm text-gray-600">{recipe.title}</h5>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </RouterLink>
  );
}

interface DatePlans {
  date: Temporal.PlainDate;
  plans: PlanSnippetValid[];
}

function DateSelect({
  plans,
  startDate,
  setStartDate,
  setSelectedDate,
  invalidatePlans,
  failedRecipeImageIds,
  onRecipeImageError,
}: {
  plans: PlanSnippetValid[] | undefined;
  startDate: Temporal.PlainDate;
  setStartDate: React.Dispatch<React.SetStateAction<Temporal.PlainDate>>;
  setSelectedDate: React.Dispatch<React.SetStateAction<Temporal.PlainDate>>;
  invalidatePlans: () => void;
  failedRecipeImageIds: ReadonlySet<string>;
  onRecipeImageError: (recipeId: string) => void;
}) {
  const [selectedOffset, setSelectedOffset] = useState(3);
  const locale = getLocale();

  const selectedDate = useMemo(
    () => startDate.add({ days: selectedOffset }),
    [startDate, selectedOffset],
  );

  const onDateClick = useCallback(
    (event: React.MouseEvent) => {
      const offset = (event.currentTarget as HTMLDivElement).dataset.offset;
      if (offset) {
        setSelectedOffset(Number(offset));
        setSelectedDate(startDate.add({ days: Number(offset) }));
      }
    },
    [startDate, setSelectedDate],
  );

  const dates: DatePlans[] = useMemo(() => {
    const dates: DatePlans[] = [
      { date: startDate, plans: [] },
      { date: startDate.add({ days: 1 }), plans: [] },
      { date: startDate.add({ days: 2 }), plans: [] },
      { date: startDate.add({ days: 3 }), plans: [] },
      { date: startDate.add({ days: 4 }), plans: [] },
      { date: startDate.add({ days: 5 }), plans: [] },
      { date: startDate.add({ days: 6 }), plans: [] },
    ];

    for (const plan of plans ?? []) {
      const date = Temporal.Instant.fromEpochMilliseconds(
        timestampDate(plan.date).getTime(),
      )
        .toZonedDateTimeISO(Temporal.Now.timeZoneId())
        .toPlainDate();
      const datePlan = dates.find((d) => d.date.equals(date));
      if (datePlan) {
        datePlan.plans.push(plan);
      }
    }
    return dates;
  }, [startDate, plans]);

  const selectedPlans = useMemo(
    () => dates.find((d) => d.date.equals(selectedDate))?.plans ?? [],
    [dates, selectedDate],
  );

  const onLeft = useCallback(() => {
    setStartDate((d) => d.subtract({ days: 7 }));
    setSelectedOffset(3);
  }, [setStartDate]);

  const onRight = useCallback(() => {
    setStartDate((d) => d.add({ days: 7 }));
    setSelectedOffset(3);
  }, [setStartDate]);

  const [swipeOffset, setSwipeOffset] = useState(0);
  const [swiping, setSwiping] = useState(false);

  const swipeHandlers = useSwipeable({
    onSwipedLeft: onRight,
    onSwipedRight: onLeft,
    onSwiping: (e) => {
      setSwipeOffset(Math.max(Math.min(e.deltaX, 40), -40));
      setSwiping(true);
    },
    onSwiped: () => {
      setSwipeOffset(0);
      setSwiping(false);
    },
    trackMouse: true,
    preventScrollOnSwipe: true,
  });

  const month = selectedDate.toLocaleString(locale, { month: "long" });

  return (
    <div>
      <ClientOnly>
        <div className="p-4 bg-white">
          <h2 className="text-gray-600 text-large mb-4">
            {m.plans_month_title({ month })}
          </h2>
          <div className="flex justify-between items-center">
            <Button
              isIconOnly
              className="bg-yellow-400 size-3"
              onClick={onLeft}
            >
              <FaArrowLeft className="text-white size-2" />
            </Button>
            <div
              className={twMerge("flex", !swiping && "transition-transform")}
              style={{ transform: `translateX(${swipeOffset}px)` }}
              {...swipeHandlers}
            >
              {dates.map(({ date, plans }, i) => {
                const representativeRecipe = plans[0]?.recipes[0];

                return (
                  <div
                    key={date.toString()}
                    className="flex flex-col gap-2 items-center"
                  >
                    <div className="text-gray-400">
                      {date.toLocaleString(locale, { weekday: "short" })}
                    </div>
                    <button
                      type="button"
                      className="p-1 md:p-10 cursor-pointer"
                      data-offset={i}
                      data-date={date.toString()}
                      onClick={onDateClick}
                    >
                      <div className="flex flex-col items-center gap-1">
                        {representativeRecipe ? (
                          <PlanRecipeImage
                            imageUrl={representativeRecipe.imageUrl}
                            title={representativeRecipe.title}
                            loadingLabel={m.plan_image_generating()}
                            hasLoadError={failedRecipeImageIds.has(
                              representativeRecipe.id,
                            )}
                            onLoadError={() =>
                              onRecipeImageError(representativeRecipe.id)
                            }
                            compact
                            className="size-9 rounded-md object-cover md:size-11"
                          />
                        ) : (
                          <div
                            aria-hidden
                            className="size-9 invisible md:size-11"
                          />
                        )}
                        <div
                          className={twMerge(
                            date.equals(selectedDate)
                              ? "text-yellow-500"
                              : "text-gray-600",
                          )}
                        >
                          {date.day}
                        </div>
                      </div>
                    </button>
                  </div>
                );
              })}
            </div>
            <Button
              isIconOnly
              className="bg-yellow-400 size-3"
              onClick={onRight}
            >
              <FaArrowRight className="text-white size-2" />
            </Button>
          </div>
        </div>
      </ClientOnly>
      <div className="flex flex-col gap-2 p-4">
        {plans === undefined && <div>{m.common_loading()}</div>}
        {selectedPlans.map((plan) => (
          <PlanSnippet
            key={plan.id}
            plan={plan}
            invalidatePlans={invalidatePlans}
            failedRecipeImageIds={failedRecipeImageIds}
            onRecipeImageError={onRecipeImageError}
          />
        ))}
      </div>
    </div>
  );
}

function Page() {
  const queryClient = useQueryClient();
  const queries = useFrontendQueries();
  const hydrated = useHydrated();

  const today = useMemo(() => Temporal.Now.plainDateISO(), []);
  const [startDate, setStartDate] = useState(today.subtract({ days: 3 }));
  const [selectedDate, setSelectedDate] = useState(today);
  const [recipeImageFailures, setRecipeImageFailures] = useState<{
    dataUpdatedAt: number;
    recipeIds: ReadonlySet<string>;
  }>(() => ({ dataUpdatedAt: 0, recipeIds: new Set() }));

  const getPlansQuery = queries.getPlans({
    startDate: new Date(
      startDate.toZonedDateTime(Temporal.Now.timeZoneId()).toInstant()
        .epochMilliseconds,
    ),
    numDays: 7,
  });

  const invalidatePlans = useCallback(() => {
    queryClient.invalidateQueries({
      queryKey: getPlansQuery.queryKey,
    });
  }, [queryClient, getPlansQuery]);

  const { data: plansRes, dataUpdatedAt } = useQuery({
    ...getPlansQuery,
    refetchInterval: (query) => {
      const failedRecipeImageIds =
        recipeImageFailures.dataUpdatedAt === query.state.dataUpdatedAt
          ? recipeImageFailures.recipeIds
          : EMPTY_RECIPE_IMAGE_IDS;
      return hasPendingRecipeImages(
        query.state.data?.plans,
        failedRecipeImageIds,
      )
        ? 3000
        : false;
    },
    refetchIntervalInBackground: true,
  });

  const failedRecipeImageIds =
    recipeImageFailures.dataUpdatedAt === dataUpdatedAt
      ? recipeImageFailures.recipeIds
      : EMPTY_RECIPE_IMAGE_IDS;
  const onRecipeImageError = useCallback(
    (recipeId: string) => {
      setRecipeImageFailures((currentFailures) => {
        const currentIds =
          currentFailures.dataUpdatedAt === dataUpdatedAt
            ? currentFailures.recipeIds
            : EMPTY_RECIPE_IMAGE_IDS;
        if (currentIds.has(recipeId)) {
          return currentFailures;
        }
        return {
          dataUpdatedAt,
          recipeIds: new Set([...currentIds, recipeId]),
        };
      });
    },
    [dataUpdatedAt],
  );

  const plans = plansRes?.plans
    .map((p) => validator.validate(PlanSnippetSchema, p))
    .filter((r) => r.kind === "valid")
    .map((r) => r.message);

  return (
    <>
      <DateSelect
        plans={plans}
        startDate={startDate}
        setStartDate={setStartDate}
        setSelectedDate={setSelectedDate}
        invalidatePlans={invalidatePlans}
        failedRecipeImageIds={failedRecipeImageIds}
        onRecipeImageError={onRecipeImageError}
      />
      <div className="flex justify-center">
        <RouterLink
          to="/plans/add"
          search={hydrated ? { start: selectedDate.toString() } : {}}
          className="block fixed bottom-30"
        >
          <Button className="text-white bg-yellow-400">
            {m.plans_add_button()}
          </Button>
        </RouterLink>
      </div>
    </>
  );
}
